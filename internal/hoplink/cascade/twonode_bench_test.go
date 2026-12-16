package cascade

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	hyclient "github.com/apernet/hysteria/core/v2/client"
	hyserver "github.com/apernet/hysteria/core/v2/server"
	"hoplink/internal/hoplink/hysteria"
	"hoplink/internal/hoplink/stats"
)

const twoNodeBlock = 4 << 20

// Measures delivered application traffic in both directions through exactly
// two nodes, with production traffic accounting, routing, pinning and masking.
func BenchmarkTwoNode(b *testing.B) {
	for _, direction := range []string{"upload", "download", "upload-after-download"} {
		for _, parallel := range []int{1, 4} {
			b.Run(fmt.Sprintf("salamander/%s/streams=%d", direction, parallel), func(b *testing.B) {
				client, target := twoNodeClient(b)
				streams := make([]net.Conn, parallel)
				for i := range streams {
					stream, err := client.TCP(target)
					if err != nil {
						b.Fatal(err)
					}
					streams[i] = stream
					b.Cleanup(func() { _ = stream.Close() })
					_ = stream.SetDeadline(time.Now().Add(3 * time.Minute))
					// Warm up both QUIC legs and exercise routing before timing.
					if err = twoNodeTransfer(stream, direction); err != nil {
						b.Fatal(err)
					}
					if direction == "upload-after-download" {
						for j := 0; j < 4; j++ {
							if err = twoNodeTransfer(stream, "download"); err != nil {
								b.Fatal(err)
							}
						}
					}
				}
				b.SetBytes(twoNodeBlock)
				b.ReportAllocs()
				b.ResetTimer()
				var wg sync.WaitGroup
				errs := make(chan error, parallel)
				for worker, stream := range streams {
					wg.Add(1)
					go func() {
						defer wg.Done()
						for i := worker; i < b.N; i += parallel {
							if err := twoNodeTransfer(stream, direction); err != nil {
								errs <- err
								return
							}
						}
					}()
				}
				wg.Wait()
				b.StopTimer()
				close(errs)
				for err := range errs {
					b.Fatal(err)
				}
				b.ReportMetric(float64(b.N)*twoNodeBlock*8/b.Elapsed().Seconds()/1e6, "Mbit/s")
			})
		}
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func twoNodeTransfer(stream net.Conn, direction string) error {
	command := byte('U')
	if direction == "download" {
		command = 'D'
	}
	if _, err := stream.Write([]byte{command}); err != nil {
		return err
	}
	if direction == "download" {
		_, err := io.CopyN(io.Discard, stream, twoNodeBlock)
		return err
	}
	if _, err := io.CopyN(stream, zeroReader{}, twoNodeBlock); err != nil {
		return err
	}
	var ack [1]byte
	_, err := io.ReadFull(stream, ack[:])
	return err
}

func twoNodeClient(t testing.TB) (hyclient.Client, string) {
	return twoNodeClientWithOptions(t, twoNodeOptions{})
}

type twoNodeOptions struct {
	exitOutbound hyserver.Outbound
	clientQUIC   *hyclient.QUICConfig
}

func twoNodeClientWithOptions(t testing.TB, options twoNodeOptions) (hyclient.Client, string) {
	t.Helper()
	certPEM, keyPEM, err := hysteria.GenerateCertificate("localhost")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pin := filepath.Join(dir, "test.crt")
	if err = os.WriteFile(pin, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	previous := stats.Default
	t.Cleanup(func() { stats.Default = previous })
	start := func(next string) string {
		collector, e := stats.Start(filepath.Join(dir, fmt.Sprintf("stats-%t.json", next != "")))
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(collector.Close)
		pc, e := (obfsConnFactory{mode: "salamander", password: "test-mask-password"}).New(nil)
		if e != nil {
			t.Fatal(e)
		}
		// The endpoint is IPv4 even if the OS chooses a dual-stack listener.
		port := pc.LocalAddr().(*net.UDPAddr).Port
		cfg := hysteria.ExitServerConfig(pc, []tls.Certificate{cert}, "test-chain-key", nil)
		cfg.Outbound = newDirectOutbound()
		if options.exitOutbound != nil && next == "" {
			cfg.Outbound = options.exitOutbound
		}
		if next != "" {
			upstream, e := newUpstreamPool(next, "test-chain-key", "localhost", pin, "salamander", "test-mask-password", "")
			if e != nil {
				t.Fatal(e)
			}
			t.Cleanup(func() { _ = upstream.Close() })
			rules, e := LoadPatternsFromText("full:direct.test")
			if e != nil {
				t.Fatal(e)
			}
			router := newEntryRouter(next, rules, Matcher{}, newChainOutbound(upstream))
			cfg.Outbound = &entryOutbound{router: router}
			cfg.RequestHook = router
		}
		srv, e := hyserver.NewServer(cfg)
		if e != nil {
			t.Fatal(e)
		}
		done := make(chan error, 1)
		go func() { done <- srv.Serve() }()
		t.Cleanup(func() { _ = srv.Close(); <-done })
		return fmt.Sprintf("127.0.0.1:%d", port)
	}
	exit := start("")
	entry := start(exit)
	var client hyclient.Client
	if options.clientQUIC != nil {
		client = fixedTwoNodeClientWithQUIC(t, entry, pin, *options.clientQUIC)
	} else {
		client = fixedTwoNodeClient(t, entry, pin)
	}
	t.Cleanup(func() { _ = client.Close() })
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			go func() {
				defer conn.Close()
				var cmd [1]byte
				for {
					if _, e := io.ReadFull(conn, cmd[:]); e != nil {
						return
					}
					switch cmd[0] {
					case 'U':
						if _, e := io.CopyN(io.Discard, conn, twoNodeBlock); e != nil {
							return
						}
						if _, e := conn.Write([]byte{1}); e != nil {
							return
						}
					case 'D':
						if _, e := io.CopyN(conn, zeroReader{}, twoNodeBlock); e != nil {
							return
						}
					default:
						return
					}
				}
			}()
		}
	}()
	return client, listener.Addr().String()
}

func TestTwoNodeDirections(t *testing.T) {
	client, target := twoNodeClient(t)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		stream, err := client.TCP(target)
		if err != nil {
			t.Fatal(err)
		}
		_ = stream.SetDeadline(time.Now().Add(15 * time.Second))
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer stream.Close()
			for _, direction := range []string{"upload", "download"} {
				if err := twoNodeTransfer(stream, direction); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestTwoRoutesOnSameHost(t *testing.T) {
	first, firstTarget := twoNodeClient(t)
	second, secondTarget := twoNodeClient(t)
	for round := 0; round < 2; round++ {
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for i, client := range []hyclient.Client{first, second} {
			target := []string{firstTarget, secondTarget}[i]
			wg.Add(1)
			go func() {
				defer wg.Done()
				conn, err := client.TCP(target)
				if err != nil {
					errs <- err
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(15 * time.Second))
				for _, direction := range []string{"upload", "download"} {
					if err := twoNodeTransfer(conn, direction); err != nil {
						errs <- err
						return
					}
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}
	}
}

func TestTwoNodeUDPSessions(t *testing.T) {
	client, _ := twoNodeClient(t)
	echo, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, e := echo.ReadFrom(buf)
			if e != nil {
				return
			}
			_, _ = echo.WriteTo(buf[:n], addr)
		}
	}()
	for i := 0; i < 4; i++ {
		session, err := client.UDP()
		if err != nil {
			t.Fatal(err)
		}
		payload := fmt.Sprintf("session-%d", i)
		if err = session.Send([]byte(payload), echo.LocalAddr().String()); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			got, _, e := session.Receive()
			if e == nil && string(got) != payload {
				e = fmt.Errorf("UDP payload=%q", got)
			}
			done <- e
		}()
		select {
		case err = <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("UDP echo timeout")
		}
		_ = session.Close()
	}
}

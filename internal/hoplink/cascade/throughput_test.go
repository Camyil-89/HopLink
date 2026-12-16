package cascade

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	hyserver "github.com/apernet/hysteria/core/v2/server"
	"hoplink/internal/hoplink/hysteria"
	"hoplink/internal/hoplink/obfs"
)

// Real TCP payload over HY2, including the entry router and masked inter-node
// traffic. Setup and handshakes are excluded; each block is acknowledged by the
// destination so SetBytes measures delivered application bytes, not queued data.
func BenchmarkCascadeThroughput(b *testing.B) {
	for _, mode := range []string{"salamander", "gecko"} {
		for _, hops := range []int{0, 1, 2} {
			b.Run(fmt.Sprintf("%s/middle=%d", mode, hops), func(b *testing.B) {
				stream := throughputChain(b, mode, hops)
				payload := make([]byte, 1<<20)
				ack := make([]byte, 1)
				b.SetBytes(int64(len(payload)))
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := io.Copy(stream, &blockReader{data: payload}); err != nil {
						b.Fatal(err)
					}
					if _, err := io.ReadFull(stream, ack); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

type blockReader struct{ data []byte }

func (r *blockReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func throughputChain(t testing.TB, mode string, hops int) net.Conn {
	t.Helper()
	certPEM, keyPEM, err := hysteria.GenerateCertificate("localhost")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pinFile := filepath.Join(t.TempDir(), "test.crt")
	if err = os.WriteFile(pinFile, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	startServer := func(next string, entry bool) string {
		raw, e := net.ListenPacket("udp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		hysteria.GrowUDPBuffers(raw)
		pc, e := obfs.NewPacketConn(raw, mode, "benchmark-mask")
		if e != nil {
			t.Fatal(e)
		}
		cfg := hysteria.ExitServerConfig(pc, []tls.Certificate{cert}, "benchmark-chain", nil)
		if next != "" {
			upstream, e := newUpstreamPool(next, "benchmark-chain", "localhost", pinFile, mode, "benchmark-mask", "")
			if e != nil {
				t.Fatal(e)
			}
			t.Cleanup(func() { _ = upstream.Close() })
			cfg.Outbound = newChainOutbound(upstream)
			if entry {
				router := newEntryRouter(next, Matcher{}, Matcher{}, newChainOutbound(upstream))
				cfg.Outbound = &entryOutbound{router: router}
				cfg.RequestHook = router
			}
		} else {
			cfg.Outbound = newDirectOutbound()
		}
		srv, e := hyserver.NewServer(cfg)
		if e != nil {
			t.Fatal(e)
		}
		done := make(chan error, 1)
		go func() { done <- srv.Serve() }()
		t.Cleanup(func() { _ = srv.Close(); <-done })
		return raw.LocalAddr().String()
	}
	next := startServer("", false)
	for i := 0; i < hops; i++ {
		if os.Getenv("HOPLINK_BENCH_LEGACY") != "1" {
			r, e := newOpaqueHop("127.0.0.1:0", next, mode)
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- r.Serve(ctx) }()
			t.Cleanup(func() { cancel(); <-done })
			next = r.LocalAddr().String()
		} else {
			next = startServer(next, false)
		}
	}
	entry := startServer(next, true)
	client, err := newUpstreamClient(entry, "benchmark-chain", "localhost", pinFile, mode, "benchmark-mask", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		for {
			if _, e = io.CopyN(io.Discard, conn, 1<<20); e != nil {
				return
			}
			if _, e = conn.Write([]byte{1}); e != nil {
				return
			}
		}
	}()
	stream, err := client.TCP(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.SetDeadline(time.Now().Add(2 * time.Minute))
	t.Cleanup(func() { _ = stream.Close() })
	return stream
}

func TestCascadeOpaqueThroughput(t *testing.T) {
	t.Setenv("HOPLINK_BENCH_LEGACY", "0")
	for _, mode := range []string{"", "salamander", "gecko"} {
		name := mode
		if name == "" {
			name = "plain"
		}
		t.Run(name, func(t *testing.T) {
			stream := throughputChain(t, mode, 2)
			if _, err := io.Copy(stream, &blockReader{data: make([]byte, 1<<20)}); err != nil {
				t.Fatal(err)
			}
			ack := make([]byte, 1)
			if _, err := io.ReadFull(stream, ack); err != nil || ack[0] != 1 {
				t.Fatalf("delivery acknowledgement: %v, %v", ack, err)
			}
		})
	}
}

func TestOpaqueHopRequiresNext(t *testing.T) {
	if _, err := newOpaqueHop("127.0.0.1:0", "", "salamander"); err == nil {
		t.Fatal("middle node must not silently become an exit")
	}
}

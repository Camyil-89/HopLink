package cascade

import (
	"crypto/tls"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	hyclient "github.com/apernet/hysteria/core/v2/client"
	hyserver "github.com/apernet/hysteria/core/v2/server"
	"hoplink/internal/hoplink/hysteria"
	"hoplink/internal/hoplink/obfs"
)

func TestFirstHopUploadLatency(t *testing.T) {
	const (
		drainBytesPerSec = 5_000_000 // 40 Mbit/s
		uploadBytes      = 12 << 20
	)
	before := measureUploadQueue(t, drainBytesPerSec, uploadBytes, 16<<20, 32<<20)
	after := measureUploadQueue(t, drainBytesPerSec, uploadBytes, 0, 0)
	t.Logf("before goodput=%.1fMbit/s queue=%dB delay=%s ping=%s", before.goodput, before.peak, before.delay, before.ping)
	t.Logf("after  goodput=%.1fMbit/s queue=%dB delay=%s ping=%s", after.goodput, after.peak, after.delay, after.ping)
	if after.goodput < 30 {
		t.Fatalf("upload goodput %.1f Mbit/s, pipe is 40", after.goodput)
	}
	if after.delay*2 > before.delay {
		t.Fatalf("queue delay %s did not fall from %s", after.delay, before.delay)
	}
	if after.delay > 700*time.Millisecond {
		t.Fatalf("upload queue delay %s (peak %d bytes)", after.delay, after.peak)
	}
}

type uploadMeasure struct {
	goodput float64
	peak    int64
	delay   time.Duration
	ping    time.Duration
}

func measureUploadQueue(t *testing.T, drainBytesPerSec, uploadBytes int, streamWindow, connWindow uint64) uploadMeasure {
	t.Helper()
	client, target, received := firstHopFixture(t, drainBytesPerSec, streamWindow, connWindow)
	return measureClientUploadQueue(t, client, target, received, drainBytesPerSec, uploadBytes)
}

func measureClientUploadQueue(t *testing.T, client hyclient.Client, target string, received *atomic.Int64, drainBytesPerSec, uploadBytes int) uploadMeasure {
	t.Helper()
	start := time.Now()
	stream, err := client.TCP(target)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(45 * time.Second))

	buf := make([]byte, 32<<10)
	buf[0] = 'B'
	var sent int64
	var peak int64
	var pingTotal time.Duration
	var pings int
	nextPing := time.Now().Add(300 * time.Millisecond)
	left := uploadBytes
	for left > 0 {
		n := len(buf)
		if n > left {
			n = left
		}
		wrote, err := stream.Write(buf[:n])
		if wrote > 0 {
			sent += int64(wrote)
			left -= wrote
			if q := sent - received.Load(); q > peak {
				peak = q
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if left > 0 && time.Now().After(nextPing) {
			pingTotal += pingThrough(t, client, target)
			pings++
			nextPing = time.Now().Add(300 * time.Millisecond)
		}
	}
	deadline := time.Now().Add(20 * time.Second)
	for received.Load() < int64(uploadBytes) && time.Now().Before(deadline) {
		if q := sent - received.Load(); q > peak {
			peak = q
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := received.Load(); got < int64(uploadBytes) {
		t.Fatalf("sink received %d of %d", got, uploadBytes)
	}
	elapsed := time.Since(start)
	var ping time.Duration
	if pings > 0 {
		ping = pingTotal / time.Duration(pings)
	}
	return uploadMeasure{
		goodput: float64(int64(uploadBytes)*8) / elapsed.Seconds() / 1e6,
		peak:    peak,
		delay:   time.Duration(float64(peak) / float64(drainBytesPerSec) * float64(time.Second)),
		ping:    ping,
	}
}

func pingThrough(t *testing.T, client hyclient.Client, target string) time.Duration {
	t.Helper()
	start := time.Now()
	stream, err := client.TCP(target)
	if err != nil {
		t.Fatalf("ping dial: %v", err)
	}
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err = stream.Write([]byte{'P'}); err != nil {
		t.Fatalf("ping write: %v", err)
	}
	var reply [1]byte
	if _, err = io.ReadFull(stream, reply[:]); err != nil || reply[0] != 'P' {
		t.Fatalf("ping reply: %v %q", err, reply[:])
	}
	return time.Since(start)
}

func firstHopFixture(t *testing.T, drainBytesPerSec int, streamWindow, connWindow uint64) (hyclient.Client, string, *atomic.Int64) {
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
	raw, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hysteria.GrowUDPBuffers(raw)
	pc, err := obfs.NewPacketConn(raw, "salamander", "benchmark-mask")
	if err != nil {
		t.Fatal(err)
	}
	cfg := hysteria.ExitServerConfig(pc, []tls.Certificate{cert}, "benchmark-chain", nil)
	if streamWindow > 0 {
		cfg.QUICConfig.InitialStreamReceiveWindow = streamWindow
		cfg.QUICConfig.MaxStreamReceiveWindow = streamWindow
		cfg.QUICConfig.InitialConnectionReceiveWindow = connWindow
		cfg.QUICConfig.MaxConnectionReceiveWindow = connWindow
	}
	var received atomic.Int64
	cfg.Outbound = pacedOutbound{rate: drainBytesPerSec, received: &received}
	srv, err := hyserver.NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve() }()
	t.Cleanup(func() {
		_ = srv.Close()
		<-serveDone
	})
	client, err := newUpstreamClient(raw.LocalAddr().String(), "benchmark-chain", "localhost", pinFile, "salamander", "benchmark-mask", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, "127.0.0.1:9", &received
}

// pacedOutbound is a TCP sink with almost no socket buffer. Write on the
// server side blocks until this sink reads, which a real Linux egress does
// and a Windows loopback socket does not.
type pacedOutbound struct {
	rate     int
	received *atomic.Int64
}

func (o pacedOutbound) TCP(string) (net.Conn, error) {
	server, sink := net.Pipe()
	go paceSink(sink, o.rate, o.received)
	return server, nil
}

func (pacedOutbound) UDP(string) (hyserver.UDPConn, error) {
	return nil, net.ErrClosed
}

func (pacedOutbound) CheckUDP(string) error { return nil }

func paceSink(conn net.Conn, rate int, received *atomic.Int64) {
	defer conn.Close()
	buf := make([]byte, 16<<10)
	var got int64
	start := time.Now()
	for {
		if got > 0 {
			allowed := int64(time.Since(start).Seconds() * float64(rate))
			if got >= allowed {
				time.Sleep(2 * time.Millisecond)
				continue
			}
		}
		n, err := conn.Read(buf)
		if n > 0 && buf[0] == 'P' && got == 0 && n <= 1 {
			_, _ = conn.Write([]byte{'P'})
			return
		}
		if n > 0 {
			got += int64(n)
			received.Add(int64(n))
		}
		if err != nil {
			return
		}
	}
}

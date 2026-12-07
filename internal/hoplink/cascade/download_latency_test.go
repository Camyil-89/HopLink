package cascade

import (
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	hyclient "github.com/apernet/hysteria/core/v2/client"
	hyserver "github.com/apernet/hysteria/core/v2/server"
)

// Exercise backpressure through both HY2 legs and the entry router with a
// slow external receiver. Track accepted source bytes, not just stream writes.
func TestTwoNodeDownloadBackpressure(t *testing.T) {
	got := measureCascadeDownload(t)
	t.Logf("goodput=%.1f Mbit/s queued=%dB equivalent_drain_time=%s", got.goodput, got.peak, got.delay)
	if got.goodput < 30 {
		t.Fatalf("slow receiver goodput %.1f Mbit/s, expected near 40", got.goodput)
	}
}

func TestTwoNodeUploadBackpressure(t *testing.T) {
	var received atomic.Int64
	client, target := twoNodeClientWithOptions(t, twoNodeOptions{
		exitOutbound: pacedOutbound{rate: cascadeDownloadRate, received: &received},
	})
	got := measureClientUploadQueue(t, client, target, &received, cascadeDownloadRate, cascadeDownloadBytes)
	t.Logf("goodput=%.1f Mbit/s queued=%dB equivalent_drain_time=%s probe_rtt=%s", got.goodput, got.peak, got.delay, got.ping)
	if got.goodput < 30 {
		t.Fatalf("slow exit goodput %.1f Mbit/s, expected near 40", got.goodput)
	}
}

const cascadeDownloadBytes = 12 << 20
const cascadeDownloadRate = 5_000_000

type downloadSource struct {
	received atomic.Int64
	written  atomic.Int64
	peak     atomic.Int64
}

func (s *downloadSource) TCP(string) (net.Conn, error) {
	a, b := net.Pipe()
	go func() {
		defer b.Close()
		var command [1]byte
		if _, err := io.ReadFull(b, command[:]); err != nil {
			return
		}
		buf := make([]byte, 16<<10)
		for sent := 0; sent < cascadeDownloadBytes; {
			n, err := b.Write(buf)
			sent += n
			written := s.written.Add(int64(n))
			q := written - s.received.Load()
			for peak := s.peak.Load(); q > peak; peak = s.peak.Load() {
				if s.peak.CompareAndSwap(peak, q) {
					break
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return a, nil
}
func (*downloadSource) UDP(string) (hyserver.UDPConn, error) { return nil, net.ErrClosed }
func (*downloadSource) CheckUDP(string) error                { return nil }

func measureCascadeDownload(t *testing.T) uploadMeasure {
	t.Helper()
	source := &downloadSource{}
	external := hyclient.QUICConfig{InitialStreamReceiveWindow: 2 << 20, MaxStreamReceiveWindow: 2 << 20, InitialConnectionReceiveWindow: 2 << 20, MaxConnectionReceiveWindow: 2 << 20}
	client, target := twoNodeClientWithOptions(t, twoNodeOptions{
		exitOutbound: source, clientQUIC: &external,
	})
	stream, err := client.TCP(target)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err = stream.Write([]byte{'D'}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	buf := make([]byte, 16<<10)
	var got int64
	for got < cascadeDownloadBytes {
		time.Sleep(time.Until(start.Add(time.Duration(float64(got) / cascadeDownloadRate * float64(time.Second)))))
		n, err := stream.Read(buf)
		got += int64(n)
		source.received.Add(int64(n))
		if err != nil && got < cascadeDownloadBytes {
			t.Fatal(err)
		}
	}
	return uploadMeasure{goodput: float64(got) * 8 / time.Since(start).Seconds() / 1e6, peak: source.peak.Load(), delay: time.Duration(float64(source.peak.Load()) / cascadeDownloadRate * float64(time.Second))}
}

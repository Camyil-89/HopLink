package cascade

import (
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	hyclient "github.com/apernet/hysteria/core/v2/client"
)

type poolProbe struct{ tcp, udp, closed atomic.Int64 }

func (p *poolProbe) TCP(string) (net.Conn, error)     { p.tcp.Add(1); return nil, net.ErrClosed }
func (p *poolProbe) UDP() (hyclient.HyUDPConn, error) { p.udp.Add(1); return nil, net.ErrClosed }
func (p *poolProbe) Close() error                     { p.closed.Add(1); return net.ErrClosed }

func TestUpstreamPoolConcurrentDistributionAndClose(t *testing.T) {
	p := &upstreamPool{}
	probes := make([]*poolProbe, upstreamPoolSize)
	for i := range probes {
		probes[i] = &poolProbe{}
		p.clients = append(p.clients, probes[i])
	}
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = p.TCP("test:443"); _, _ = p.UDP() }()
	}
	wg.Wait()
	var tcp, udp int64
	for _, probe := range probes {
		tcp += probe.tcp.Load()
		udp += probe.udp.Load()
		if probe.tcp.Load()+probe.udp.Load() != 32 {
			t.Fatal("uneven distribution")
		}
	}
	if tcp != 64 || udp != 64 {
		t.Fatalf("lost calls: TCP=%d UDP=%d", tcp, udp)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !errors.Is(p.Close(), net.ErrClosed) {
				t.Error("close error lost")
			}
		}()
	}
	wg.Wait()
	for _, probe := range probes {
		if probe.closed.Load() != 1 {
			t.Fatal("member closed more than once")
		}
	}
}

func TestUpstreamPoolNoNextAndInvalidPin(t *testing.T) {
	p, err := newUpstreamPool(" ", "test", "", "", "salamander", "test-mask", "")
	if p != nil || err != nil {
		t.Fatalf("no next: %v, %v", p, err)
	}
	if _, err = newUpstreamPool("127.0.0.1:12345", "test", "", t.TempDir()+"/missing.crt", "salamander", "test-mask", ""); err == nil {
		t.Fatal("missing pin accepted")
	}
}

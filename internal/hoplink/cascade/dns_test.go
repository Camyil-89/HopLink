package cascade

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDNSCacheExpiryAndConcurrentLookups(t *testing.T) {
	c := newDNSCache()
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	c.lookup = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip" || host != "example.com" {
			t.Errorf("lookup %s %s", network, host)
		}
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, err := c.resolve("EXAMPLE.com.")
			if err != nil || len(a) != 1 {
				t.Errorf("resolve: %v", err)
			}
		}()
	}
	<-entered
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("concurrent requests made %d DNS lookups", calls.Load())
	}
	now = now.Add(time.Minute - time.Nanosecond)
	_, _ = c.resolve("example.com")
	if calls.Load() != 1 {
		t.Fatal("cache expired early")
	}
	now = now.Add(time.Nanosecond)
	_, _ = c.resolve("example.com")
	if calls.Load() != 2 {
		t.Fatal("cache must expire at one minute")
	}
}

func TestDNSFailureAndNegativeCache(t *testing.T) {
	c := newDNSCache()
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	calls := 0
	c.lookup = func(ctx context.Context, _, _ string) ([]netip.Addr, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Error("DNS lookup needs a timeout")
		}
		return nil, errors.New("offline")
	}
	m, _ := LoadPatternsFromText("ip:192.0.2.0/24")
	r := newEntryRouter("next", m, Matcher{}, newChainOutbound(nil))
	r.dns = c
	for i := 0; i < 2; i++ {
		local, target := r.outboundRoute("example.com:443")
		if local || target != "example.com:443" {
			t.Fatal("DNS failure must preserve upstream hostname")
		}
	}
	if calls != 1 {
		t.Fatal("negative answers not cached")
	}
	now = now.Add(time.Minute)
	c.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		calls++
		return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
	}
	if local, target := r.outboundRoute("example.com:443"); !local || target != "192.0.2.1:443" {
		t.Fatal("DNS must recover after expiry")
	}
}

func TestDNSRoutingPinsMatchingAddressAndRechecksRules(t *testing.T) {
	m, _ := LoadPatternsFromText("ip:192.0.2.0/24\nip:2001:db8::/32\ndomain:direct.example")
	r := newEntryRouter("next", m, Matcher{}, newChainOutbound(nil))
	calls := 0
	r.dns.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		calls++
		return []netip.Addr{netip.MustParseAddr("203.0.113.1"), netip.MustParseAddr("192.0.2.42")}, nil
	}
	if local, target := r.outboundRoute("direct.example:443"); !local || target != "direct.example:443" || calls != 0 {
		t.Fatal("domain match must skip DNS")
	}
	r.storeRoute(true) // TLS SNI already matched in the request hook.
	if local, target := r.outboundRoute("other.example:443"); !local || target != "other.example:443" || calls != 0 {
		t.Fatal("SNI match must skip DNS")
	}
	if local, target := r.outboundRoute("cdn.example:443"); !local || target != "192.0.2.42:443" {
		t.Fatalf("must pin the matching IP: %v %s", local, target)
	}
	_, _ = r.outboundRoute("cdn.example:443")
	if calls != 1 {
		t.Fatal("DNS cache unused")
	}
	r.patterns.Store(&routePatterns{})
	if local, target := r.outboundRoute("cdn.example:443"); local || target != "cdn.example:443" {
		t.Fatal("cached DNS must not cache route decisions")
	}
	r.patterns.Store(&routePatterns{domainPatterns: m})
	if local, _ := r.outboundRoute("192.0.2.8:443"); !local || calls != 1 {
		t.Fatal("IP destination must not use DNS")
	}
	r.dns.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("2001:db8::42")}, nil
	}
	if local, target := r.outboundRoute("ipv6.example:443"); !local || target != "[2001:db8::42]:443" {
		t.Fatal("IPv6 destination not pinned")
	}
}

func TestEstablishedTCPUnaffectedByDNSExpiryAndRuleReplacement(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.Copy(conn, conn)
	}()
	m, _ := LoadPatternsFromText("ip:127.0.0.1/32")
	r := newEntryRouter("next", m, Matcher{}, newChainOutbound(nil))
	now := time.Unix(1000, 0)
	r.dns.now = func() time.Time { return now }
	calls := 0
	r.dns.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		calls++
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	conn, err := r.TCPOut(net.JoinHostPort("synthetic.invalid", port))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { conn.Close(); <-done }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	exchange := func() {
		t.Helper()
		if _, err := conn.Write([]byte("hello")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 5)
		if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "hello" {
			t.Fatalf("existing connection broken: %v", err)
		}
	}
	exchange()
	now = now.Add(2 * time.Minute)
	r.patterns.Store(&routePatterns{})
	exchange()
	if calls != 1 {
		t.Fatal("established TCP must not resolve DNS again")
	}
	if _, err := r.TCPOut(net.JoinHostPort("synthetic.invalid", port)); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("new connection must use new upstream route: %v", err)
	}
}

func TestPinnedUDPDoesNotResolveOrSwitchAfterRefresh(t *testing.T) {
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		b := make([]byte, 64)
		for i := 0; i < 2; i++ {
			n, a, err := server.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = server.WriteTo(b[:n], a)
		}
	}()
	m, _ := LoadPatternsFromText("ip:127.0.0.1/32")
	r := newEntryRouter("next", m, Matcher{}, newChainOutbound(nil))
	calls := 0
	r.dns.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		calls++
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	_, port, _ := net.SplitHostPort(server.LocalAddr().String())
	original := net.JoinHostPort("synthetic.invalid", port)
	// The UDP probe must not consume a hook's pending decision.
	r.storeRoute(false)
	if err := r.CheckUDPOut(original); err != nil {
		t.Fatal(err)
	}
	conn, err := r.UDPOut(original)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	pinned := conn.(*pinnedUDPConn)
	_ = pinned.UDPConn.(*directUDPConn).SetDeadline(time.Now().Add(3 * time.Second))
	for i := 0; i < 2; i++ {
		if i == 1 {
			r.patterns.Store(&routePatterns{})
		}
		if _, err := conn.WriteTo([]byte("hello"), original); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 16)
		n, addr, err := conn.ReadFrom(b)
		if err != nil || string(b[:n]) != "hello" || addr != original {
			t.Fatalf("UDP changed destination: %s %v", addr, err)
		}
	}
	if calls != 1 {
		t.Fatal("UDP data path must not use DNS")
	}
	<-done
}

func TestDNSCacheBounded(t *testing.T) {
	c := newDNSCache()
	c.lookup = func(context.Context, string, string) ([]netip.Addr, error) { return nil, errors.New("no address") }
	for i := 0; i < maxDNSCacheEntries+100; i++ {
		_, _ = c.resolve(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}).String())
	}
	if len(c.entries) != maxDNSCacheEntries {
		t.Fatalf("cache size %d", len(c.entries))
	}
}

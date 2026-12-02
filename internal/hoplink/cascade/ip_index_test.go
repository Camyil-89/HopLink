package cascade

import (
	"math/rand"
	"net/netip"
	"testing"
)

func TestIPIndexAgainstPrefixContains(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	var index ipIndex
	var prefixes []netip.Prefix
	for i := 0; i < 1500; i++ {
		var raw [16]byte
		_, _ = rng.Read(raw[:])
		addr := netip.AddrFrom16(raw)
		bits := 8 + rng.Intn(121)
		if i%2 == 0 {
			addr = netip.AddrFrom4([4]byte{raw[0], raw[1], raw[2], raw[3]})
			bits = 8 + rng.Intn(25)
		}
		p := netip.PrefixFrom(addr, bits).Masked()
		prefixes = append(prefixes, p)
		index.add(p)
	}
	for i := 0; i < 4000; i++ {
		var raw [16]byte
		_, _ = rng.Read(raw[:])
		a := netip.AddrFrom16(raw)
		if i%2 == 0 {
			a = netip.AddrFrom4([4]byte{raw[0], raw[1], raw[2], raw[3]})
		}
		want := false
		for _, p := range prefixes {
			if p.Contains(a) {
				want = true
				break
			}
		}
		if got := index.contains(a); got != want {
			t.Fatalf("%s got %v want %v", a, got, want)
		}
	}
}
func TestIPIndexBoundaries(t *testing.T) {
	for _, rule := range []string{"192.0.2.0/24", "2001:db8::/32", "0.0.0.0/0", "::/0", "::ffff:192.0.2.0/120"} {
		var index ipIndex
		p := netip.MustParsePrefix(rule)
		index.add(p)
		index.add(p)
		addr := p.Addr().Unmap()
		if !index.contains(addr) {
			t.Fatalf("missing prefix root %s", rule)
		}
	}
	var index ipIndex
	index.add(netip.MustParsePrefix("192.0.2.0/24"))
	if !index.contains(netip.MustParseAddr("192.0.2.255")) || index.contains(netip.MustParseAddr("192.0.3.0")) || index.contains(netip.Addr{}) {
		t.Fatal("IPv4 boundaries")
	}
}
func BenchmarkIPIndex8699(b *testing.B) {
	var index ipIndex
	for i := 0; i < 8699; i++ {
		index.add(netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 0}), 24))
	}
	addr := netip.MustParseAddr("10.33.250.42")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = index.contains(addr)
	}
}

func BenchmarkIPLinear8699(b *testing.B) {
	var prefixes []netip.Prefix
	for i := 0; i < 8699; i++ {
		prefixes = append(prefixes, netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 0}), 24))
	}
	addr := netip.MustParseAddr("10.33.250.42")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, p := range prefixes {
			if p.Contains(addr) {
				break
			}
		}
	}
}

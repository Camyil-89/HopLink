package cascade

import (
	"crypto/sha256"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Set HOPLINK_BENCH_DATA to a directory containing the three downloaded sources.
// Network access is deliberately outside timed sections and ordinary tests.
func benchmarkSources(t testing.TB) map[string][]string {
	t.Helper()
	dir := os.Getenv("HOPLINK_BENCH_DATA")
	if dir == "" {
		t.Skip("set HOPLINK_BENCH_DATA to run real-source measurements")
	}
	result := make(map[string][]string)
	var combined []string
	for _, name := range []string{"amnezia.json", "ru-all.json", "geosite.dat"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		rules, err := ParseSourceRules(data)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s bytes=%d sha256=%x rules=%d", name, len(data), sha256.Sum256(data), len(rules))
		result[name] = rules
		combined = append(combined, rules...)
	}
	result["combined"] = combined
	return result
}

var benchmarkMatchResult bool

func BenchmarkSourceIndex(b *testing.B) {
	for name, rules := range benchmarkSources(b) {
		b.Run(name, func(b *testing.B) {
			m, err := compilePatterns(rules)
			if err != nil {
				b.Fatal(err)
			}
			var domains, full, ips []string
			for _, r := range rules {
				if s, ok := strings.CutPrefix(r, "domain:"); ok {
					domains = append(domains, s)
				}
				if s, ok := strings.CutPrefix(r, "full:"); ok {
					full = append(full, s)
				}
				if s, ok := strings.CutPrefix(r, "ip:"); ok {
					prefix, err := netip.ParsePrefix(s)
					if err != nil {
						b.Fatal(err)
					}
					ips = append(ips, prefix.Addr().String())
				}
			}
			cases := map[string]string{"deny_miss": "unlisted-hoplink-benchmark.invalid"}
			if !m.Match("192.0.2.1") {
				cases["deny_ip_miss"] = "192.0.2.1"
			}
			for kind, values := range map[string][]string{"domain": domains, "full": full, "ip": ips} {
				if len(values) == 0 {
					continue
				}
				for label, i := range map[string]int{"first": 0, "middle": len(values) / 2, "last": len(values) - 1} {
					host := values[i]
					if !m.Match(host) {
						b.Fatalf("expected hit %q", host)
					}
					cases["allow_"+kind+"_"+label] = host
					if kind == "domain" {
						cases["allow_subdomain_"+label] = "api.deep." + host
					}
				}
			}
			if m.Match(cases["deny_miss"]) {
				b.Fatal("miss fixture matches")
			}
			for label, host := range cases {
				b.Run(label, func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						benchmarkMatchResult = m.Match(host)
					}
				})
			}
		})
	}
}

func TestSourceIndexMemory(t *testing.T) {
	for name, rules := range benchmarkSources(t) {
		t.Run(name, func(t *testing.T) {
			// Inputs remain live across both GCs: only retained matcher heap is counted.
			runtime.GC()
			var before, built, after runtime.MemStats
			runtime.ReadMemStats(&before)
			m, err := compilePatterns(rules)
			if err != nil {
				t.Fatal(err)
			}
			runtime.ReadMemStats(&built)
			runtime.GC()
			runtime.ReadMemStats(&after)
			t.Logf("MEMORY %s rules=%d retained_heap_bytes=%d build_alloc_bytes=%d runtime_sys_bytes=%d", name, m.RuleCount(), int64(after.HeapAlloc)-int64(before.HeapAlloc), built.TotalAlloc-before.TotalAlloc, after.Sys)
			runtime.KeepAlive(rules)
			runtime.KeepAlive(m)
		})
	}
}

func TestSourceIndexEquivalent(t *testing.T) {
	for name, rules := range benchmarkSources(t) {
		m, err := compilePatterns(rules)
		if err != nil {
			t.Fatal(err)
		}
		// A deliberately uncompressed reference retains every source rule.
		var reference Matcher
		for _, rule := range rules {
			if err := reference.addRule(rule); err != nil {
				t.Fatal(err)
			}
		}
		reference.domainSuffixes = packStrings(reference.domainSuffixes)
		reference.fullHosts = packStrings(reference.fullHosts)
		for i, rule := range rules {
			_, host, ok := strings.Cut(rule, ":")
			if !ok {
				continue
			}
			for _, candidate := range []string{host, "api." + host, strings.ToUpper(host), "not" + host, host + ".invalid", fmt.Sprintf("absent-%d.invalid", i)} {
				if got, want := m.Match(candidate), reference.matchReference(candidate); got != want {
					t.Fatalf("%s %q got %v want %v", name, candidate, got, want)
				}
			}
		}
	}
}

func TestCompactIndexEquivalent(t *testing.T) {
	rules := []string{"domain:ru", "domain:local", "domain:example.com", "domain:deep.example.com", "domain:sub.ru", "domain:sub.local", "full:exact.example.com", "full:exact.org", "full:.local", "keyword:needle", "regexp:^CaseSensitive$", "ip:192.0.2.0/24", "ip:2001:db8::/32", "ip:fe80::/10"}
	m, err := compilePatterns(rules)
	if err != nil {
		t.Fatal(err)
	}
	var reference Matcher
	for _, r := range rules {
		if err := reference.addRule(r); err != nil {
			t.Fatal(err)
		}
	}
	reference.domainSuffixes = packStrings(reference.domainSuffixes)
	if m.RuleCount() != len(rules) || len(m.domainSuffixes) != 1 || len(m.fullHosts) != 3 {
		t.Fatalf("incorrect compaction: %+v", m)
	}
	for _, host := range []string{"", "ru", ".ru", "a.ru", "A.RU", "notru", "local", ".local", "a.local", "example.com", "deep.example.com", "notexample.com", "example.com.invalid", "exact.org", "EXACT.ORG", "api.exact.org", "a..example.com", "needle.org", "NEEDLE.org", "CaseSensitive", "casesensitive", "192.0.2.1", "192.0.3.1", "::ffff:192.0.2.1", "2001:db8::1", "fe80::1%eth0", "FE80::2", "bad:ip", "1example.org"} {
		if got, want := m.Match(host), reference.matchReference(host); got != want {
			t.Errorf("%q got %v want %v", host, got, want)
		}
	}
}

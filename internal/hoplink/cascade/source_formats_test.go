package cascade

import (
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

func pbBytes(field int, value []byte) []byte {
	b := binary.AppendUvarint(nil, uint64(field<<3|2))
	b = binary.AppendUvarint(b, uint64(len(value)))
	return append(b, value...)
}
func pbDomain(kind uint64, value string) []byte {
	b := binary.AppendUvarint(nil, 8)
	b = binary.AppendUvarint(b, kind)
	return append(b, pbBytes(2, []byte(value))...)
}
func pbSite(tag string, domains ...[]byte) []byte {
	b := pbBytes(1, []byte(tag))
	for _, d := range domains {
		b = append(b, pbBytes(2, d)...)
	}
	return pbBytes(1, b)
}

func TestSingBoxSourceSemantics(t *testing.T) {
	rules, err := ParseSourceRules([]byte(`{"version":1,"rules":[{"domain":["Exact.EXAMPLE"],"domain_suffix":["vk.com"],"domain_keyword":["needle"],"domain_regex":["^CaseSensitive$" ]},{"ip_cidr":["192.0.2.9/24","2001:db8::/32"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	m, err := compilePatterns(rules)
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{"exact.example": true, "sub.exact.example": false, "api.vk.com": true, "notvk.com": false, "hasneedle.example": true, "CaseSensitive": true, "casesensitive": false, "192.0.2.42": true, "2001:db8::1": true, "192.0.3.1": false} {
		if m.Match(host) != want {
			t.Errorf("%s want %v", host, want)
		}
	}
	for _, text := range []string{`{"version":1,"rules":[{"domain":["a.com"],"port":[22]}]}`, `{"version":1,"rules":[{"domain_regex":["["]}]}`, `{"version":9,"rules":[{"domain":["a.com"]}]}`} {
		if _, err := ParseSourceRules([]byte(text)); err == nil {
			t.Errorf("unsupported JSON accepted: %s", text)
		}
	}
}

func TestGeositeOnlyImportsDirectCategory(t *testing.T) {
	data := pbSite("RU-BLOCKED", pbDomain(2, "blocked.example"))
	data = append(data, pbSite("CATEGORY-ADS-ALL", pbDomain(2, "ads.example"))...)
	data = append(data, pbSite("CATEGORY-RU", pbDomain(0, "needle"), pbDomain(1, "^CaseSensitive$"), pbDomain(2, "vk.com"), pbDomain(3, "exact.example"))...)
	rules, err := ParseSourceRules(data)
	if err != nil {
		t.Fatal(err)
	}
	m, err := compilePatterns(rules)
	if err != nil {
		t.Fatal(err)
	}
	if m.RuleCount() != 4 || !m.Match("api.vk.com") || !m.Match("exact.example") || m.Match("sub.exact.example") || m.Match("blocked.example") || m.Match("ads.example") || !m.Match("CaseSensitive") || m.Match("casesensitive") {
		t.Fatal("wrong geosite categories or rule types")
	}
	for _, bad := range [][]byte{data[:len(data)-1], pbSite("RU-BLOCKED", pbDomain(2, "blocked.example")), pbSite("category-ru", pbDomain(9, "bad.example")), {10, 255, 255}} {
		if _, err := ParseSourceRules(bad); err == nil {
			t.Fatal("invalid geosite accepted")
		}
	}
}

func TestCanonicalDedupAcrossFormatsSourcesAndLegacyFiles(t *testing.T) {
	a := `[{"hostname":"VK.COM.","ip":""},{"hostname":"192.0.2.42/24","ip":""}]`
	b := `{"version":1,"rules":[{"domain_suffix":["vk.com"]},{"ip_cidr":["192.0.2.0/24"]}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			fmt.Fprint(w, a)
		case "/b":
			fmt.Fprint(w, b)
		default:
			_, _ = w.Write(pbSite("CATEGORY-RU", pbDomain(2, "vk.com")))
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")
	if err := os.WriteFile(one, []byte("domain:vk.com\nip:192.0.2.0/24\n"+srv.URL+"/a\n"+srv.URL+"/b"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(two, []byte("domain:VK.COM\n"+srv.URL+"/geo"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := loadPatternsFiles(t.Context(), []string{one, two}, false)
	if err != nil {
		t.Fatal(err)
	}
	if m.RuleCount() != 2 || m.sourceCount != 3 || m.ipRules != 1 || m.inputRules <= m.RuleCount() {
		t.Fatalf("dedup counts: total=%d ips=%d sources=%d input=%d", m.RuleCount(), m.ipRules, m.sourceCount, m.inputRules)
	}
	if !m.Match("api.vk.com") || !m.Match("192.0.2.1") {
		t.Fatal("merged rules missing")
	}
	aliases, err := compilePatterns([]string{"ip:192.0.2.1", "192.0.2.1/32", "ip:::ffff:192.0.2.1", "domain:VK.COM.", "domain:vk.com", "^Case$", "^case$"})
	if err != nil {
		t.Fatal(err)
	}
	if aliases.RuleCount() != 4 {
		t.Fatalf("canonical aliases: %d", aliases.RuleCount())
	}
	if unsafe.Sizeof(ipNode{}) != 8 {
		t.Fatal("IP node no longer compact")
	}
}

func TestPackedDomainsAndCompactedSubnetIndex(t *testing.T) {
	m, err := compilePatterns([]string{"ip:192.0.2.1/32", "ip:192.0.2.0/24", "ip:192.0.2.128/25", "domain:b.example", "domain:a.example"})
	if err != nil {
		t.Fatal(err)
	}
	if cap(m.ipIndex.nodes) != len(m.ipIndex.nodes) || cap(m.domainSuffixes) != len(m.domainSuffixes) {
		t.Fatal("unused allocation capacity retained")
	}
	if len(m.ipIndex.nodes) > 24 || !m.Match("192.0.2.255") || m.Match("192.0.3.0") {
		t.Fatal("covered subnet nodes not removed")
	}
	if strings.Join(m.domainSuffixes, ",") != "a.example,b.example" {
		t.Fatal("domain index not sorted")
	}
}

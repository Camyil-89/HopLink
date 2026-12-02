package cascade

import (
	"net/netip"
	"sort"
	"strings"
)

func (m Matcher) matchReference(value string) bool {
	if m.ruleCount == 0 {
		return false
	}
	if addr, err := netip.ParseAddr(value); err == nil {
		if m.matchIP(addr) {
			return true
		}
	}
	lower := asciiAllLower(value)
	if lower {
		for _, h := range m.fullHosts {
			if value == h {
				return true
			}
		}
	} else {
		for _, h := range m.fullHosts {
			if asciiEqualFold(value, h) {
				return true
			}
		}
	}
	for _, tld := range m.tldDotSuffixes {
		if hostHasTLDSuffixFold(value, tld, lower) {
			return true
		}
	}
	// Test host suffixes with binary search instead of scanning all domains.
	folded := value
	if !lower {
		folded = asciiLower(value)
	}
	for tail := folded; ; {
		i := sort.SearchStrings(m.domainSuffixes, tail)
		if i < len(m.domainSuffixes) && m.domainSuffixes[i] == tail {
			return true
		}
		dot := strings.IndexByte(tail, '.')
		if dot < 0 {
			break
		}
		tail = tail[dot+1:]
	}
	for _, label := range m.labelRoots {
		if len(value) < len(label) {
			continue
		}
		if hostHasSuffixDomainFold(value, label, lower) {
			return true
		}
	}
	if lower {
		for _, kw := range m.keywords {
			if asciiContainsLower(value, kw) {
				return true
			}
		}
	} else {
		for _, kw := range m.keywords {
			if asciiContainsFold(value, kw) {
				return true
			}
		}
	}
	for _, re := range m.regexps {
		if re.MatchString(value) {
			return true
		}
	}
	return false
}

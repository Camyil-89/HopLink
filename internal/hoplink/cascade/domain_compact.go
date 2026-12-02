package cascade

import (
	"sort"
	"strings"
)

// Remove only rules whose entire match set is covered by another domain
// rule. Keep ruleCount intact: statistics describe source rules, not storage.
func (m *Matcher) pruneCoveredDomains() {
	sort.Strings(m.domainSuffixes)
	covered := func(host string) bool {
		for _, tld := range m.tldDotSuffixes {
			if hostHasTLDSuffixFold(host, tld, true) {
				return true
			}
		}
		for _, root := range m.labelRoots {
			if hostHasSuffixDomainFold(host, root, true) {
				return true
			}
		}
		tail := host
		dot := strings.IndexByte(tail, '.')
		if dot < 0 {
			return false
		}
		tail = tail[dot+1:]
		for {
			i := sort.SearchStrings(m.domainSuffixes, tail)
			if i < len(m.domainSuffixes) && m.domainSuffixes[i] == tail {
				return true
			}
			dot := strings.IndexByte(tail, '.')
			if dot < 0 {
				return false
			}
			tail = tail[dot+1:]
		}
	}
	// Do not mutate the search slice until every coverage check has finished.
	domains := make([]string, 0, len(m.domainSuffixes))
	for _, host := range m.domainSuffixes {
		if !covered(host) {
			domains = append(domains, host)
		}
	}
	// Retain full hosts even when covered: exact hits avoid suffix searches.
	m.domainSuffixes = domains
}

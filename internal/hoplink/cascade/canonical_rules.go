package cascade

import (
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// Canonical text is only a build/cache format. The live matcher owns compact
// indexes, not source documents, per-source maps, or a duplicate text rule list.
func canonicalRule(line string) (string, error) {
	line = normalizeRuleLine(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", nil
	}
	if strings.HasPrefix(line, "https://") || strings.HasPrefix(line, "http://") {
		if err := validateSourceURL(line); err != nil {
			return "", err
		}
		return line, nil
	}
	value := strings.TrimSpace(strings.TrimPrefix(line, "ip:"))
	if addr, err := netip.ParseAddr(value); err == nil {
		addr = addr.Unmap()
		return "ip:" + netip.PrefixFrom(addr, addr.BitLen()).String(), nil
	}
	if p, err := netip.ParsePrefix(value); err == nil {
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		return "ip:" + p.Masked().String(), nil
	}
	if strings.HasPrefix(line, "ip:") {
		return "", fmt.Errorf("invalid IP rule")
	}
	for _, prefix := range []string{"domain:", "full:", "keyword:"} {
		if value, ok := strings.CutPrefix(line, prefix); ok {
			value = strings.ToLower(strings.TrimSpace(value))
			if prefix != "keyword:" {
				value = strings.TrimSuffix(value, ".")
			}
			if value == "" {
				return "", fmt.Errorf("empty %s rule", prefix)
			}
			return prefix + value, nil
		}
	}
	// Regex case and escapes are significant and must never be lowercased.
	return "regexp:" + strings.TrimPrefix(line, "regexp:"), nil
}
func canonicalRules(lines []string) ([]string, error) {
	seen := make(map[string]struct{}, len(lines))
	rules := make([]string, 0, len(lines))
	for _, line := range lines {
		rule, err := canonicalRule(line)
		if err != nil {
			return nil, err
		}
		if rule == "" {
			continue
		}
		if value, ok := strings.CutPrefix(rule, "regexp:"); ok {
			if _, err := regexp.Compile(value); err != nil {
				return nil, err
			}
		}
		if _, ok := seen[rule]; ok {
			continue
		}
		seen[rule] = struct{}{}
		rules = append(rules, rule)
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("rules source is empty")
	}
	sort.Strings(rules)
	return rules, nil
}

// Pack sorted strings into one backing allocation and discard build capacity.
func packStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	sort.Strings(values)
	packed := strings.Join(values, "")
	result := make([]string, len(values))
	pos := 0
	for i, value := range values {
		result[i] = packed[pos : pos+len(value)]
		pos += len(value)
	}
	return result
}

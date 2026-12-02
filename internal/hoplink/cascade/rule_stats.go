package cascade

import (
	"hoplink/internal/hoplink/stats"
	"time"
)

func (r *entryRouter) publishRuleStats(previous stats.RulesStats, delay time.Duration, failed bool) stats.RulesStats {
	p := r.patterns.Load()
	total := p.domainPatterns.RuleCount() + p.sniPatterns.RuleCount()
	now := time.Now().UTC()
	value := stats.RulesStats{Total: total, AppliedAt: previous.AppliedAt, CheckedAt: now.Format(time.RFC3339), NextCheckAt: now.Add(delay).Format(time.RFC3339), Pending: failed || p.domainPatterns.pendingSources || p.sniPatterns.pendingSources}
	for _, m := range []Matcher{p.domainPatterns, p.sniPatterns} {
		value.IPs += m.ipRules
		value.Domains += len(m.domainSuffixes) + len(m.fullHosts) + len(m.tldDotSuffixes) + len(m.labelRoots)
		value.Keywords += len(m.keywords)
		value.Regexps += len(m.regexps)
		value.Sources += m.sourceCount
		value.Duplicates += m.inputRules - m.RuleCount()
		value.IPIndexBytes += len(m.ipIndex.nodes) * 8
	}
	if failed {
		value.LastError = "Не удалось обновить списки; используются предыдущие правила"
	} else {
		value.AppliedAt = now.Format(time.RFC3339)
	}
	stats.Default.SetRules(value)
	return value
}

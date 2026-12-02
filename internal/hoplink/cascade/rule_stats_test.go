package cascade

import (
	"hoplink/internal/hoplink/stats"
	"testing"
	"time"
)

func TestRuleStatsReportUniqueCountsAndPreserveLastAppliedOnFailure(t *testing.T) {
	m, err := compilePatterns([]string{"domain:vk.com", "domain:VK.COM.", "ip:192.0.2.0/24", "ip:192.0.2.8/24", "keyword:cdn", "^Exact$"})
	if err != nil {
		t.Fatal(err)
	}
	m.sourceCount = 3
	r := newEntryRouter("next", m, Matcher{}, nil)
	value := r.publishRuleStats(stats.RulesStats{}, 6*time.Hour, false)
	if value.Total != 4 || value.Domains != 1 || value.IPs != 1 || value.Keywords != 1 || value.Regexps != 1 || value.Duplicates != 2 || value.Sources != 3 || value.IPIndexBytes == 0 {
		t.Fatalf("wrong counters: %+v", value)
	}
	if value.AppliedAt == "" || value.Pending {
		t.Fatal("wrong success state")
	}
	failed := r.publishRuleStats(value, time.Minute, true)
	if !failed.Pending || failed.LastError == "" || failed.AppliedAt != value.AppliedAt || failed.Total != 4 {
		t.Fatalf("failed refresh lost metadata: %+v", failed)
	}
}

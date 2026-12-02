package stats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRulesPersistAlongsideTraffic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.json")
	c, err := Start(path)
	if err != nil {
		t.Fatal(err)
	}
	c.SetRules(RulesStats{Total: 100, Domains: 30, IPs: 70, Sources: 3, AppliedAt: "2026-12-02T00:00:00Z"})
	c.LogTraffic("user", 1024, 2048)
	c.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file File
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if file.Rules == nil || file.Rules.Total != 100 || file.Total.In != 2 {
		t.Fatal("rules or traffic not persisted")
	}
	c2 := &Collector{path: path, userArchive: make(map[string][]DayStat)}
	if err := c2.load(); err != nil || c2.rules == nil || c2.rules.Total != 100 {
		t.Fatalf("rules reload: %v", err)
	}
	Default = nil
}

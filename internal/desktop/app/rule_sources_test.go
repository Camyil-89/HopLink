package desktop

import (
	"encoding/json"
	"testing"
)

func TestRuleSourceDefaultsAndRouteIsolation(t *testing.T) {
	a := &App{config: defaultConfig()}
	empty := ""
	a.config.Routes = []Route{{ID: "old", Name: "Old"}, {ID: "empty", Name: "Empty", CascadeRuleSources: &empty, CascadeRefreshHours: 24}}
	a.config.ActiveRouteID = "old"
	if err := a.prepareRoutesLocked(); err != nil {
		t.Fatal(err)
	}
	if a.config.CascadeRuleSources != defaultRuleSource || a.config.CascadeRefreshHours != 6 {
		t.Fatal("legacy route must get defaults")
	}
	a.config.CascadeRuleSources = "https://example.com/custom.json"
	a.config.CascadeRefreshHours = 2
	a.storeActiveRouteLocked()
	a.config.ActiveRouteID = "empty"
	a.loadActiveRouteLocked()
	if a.config.CascadeRuleSources != "" || a.config.CascadeRefreshHours != 24 {
		t.Fatal("route settings leaked or empty list replaced")
	}
	data, err := json.Marshal(a.config.Routes)
	if err != nil {
		t.Fatal(err)
	}
	var routes []Route
	if err := json.Unmarshal(data, &routes); err != nil {
		t.Fatal(err)
	}
	if routes[1].CascadeRuleSources == nil || *routes[1].CascadeRuleSources != "" {
		t.Fatal("explicitly empty must survive save/reload")
	}
	a.config.ActiveRouteID = "old"
	a.loadActiveRouteLocked()
	if a.config.CascadeRuleSources != "https://example.com/custom.json" || a.config.CascadeRefreshHours != 2 {
		t.Fatal("route settings lost")
	}
}

func TestRuleSourceRefreshDeployment(t *testing.T) {
	for _, hours := range []int{1, 2, 4, 6, 8, 12, 16, 24} {
		if ruleRefreshHours(hours) != hours {
			t.Fatalf("unsupported interval %d", hours)
		}
	}
	cfg := AppConfig{Port: 22033, ChainMode: ChainModeCascade, CascadeRefreshHours: 16}
	args := routeNodeArgs(cfg, []Server{{Host: "entry"}, {Host: "exit"}}, 0, "/opt/route")
	if !containsAll(args, "-cascade-rules-refresh-hours 16") {
		t.Fatalf("missing interval: %v", args)
	}
}

package desktop

import (
	"hoplink/internal/hoplink/stats"
	"path/filepath"
	"testing"
)

func TestLocalStatsCacheIsRouteScopedAndSurvivesFailure(t *testing.T) {
	a := &App{configPath: filepath.Join(t.TempDir(), "settings.json")}
	a.config.Routes = []Route{{ID: "a", DeployedServers: []Server{{ID: "node", Host: "example.com"}}}, {ID: "b", DeployedServers: []Server{{ID: "node", Host: "example.com"}}}}
	rows := []RouteHopStats{{ServerID: "node", ServerHost: "example.com", Stats: HopTrafficStats{Rules: &stats.RulesStats{Total: 42}}}}
	a.cacheHopStats("a", rows)
	cached, err := a.GetCachedRouteTrafficStats("a")
	if err != nil || len(cached) != 1 || !cached[0].Cached || cached[0].Stats.Rules.Total != 42 {
		t.Fatalf("local snapshot: %v", err)
	}
	other, err := a.GetCachedRouteTrafficStats("b")
	if err != nil || len(other) != 0 {
		t.Fatal("route cache leaked")
	}
	failed := a.cacheHopStats("a", []RouteHopStats{{ServerID: "node", ServerHost: "example.com", Error: "offline"}})
	if !failed[0].Cached || failed[0].Stats.Rules.Total != 42 || failed[0].Error != "offline" {
		t.Fatal("offline must retain last rules snapshot")
	}
	a.config.Routes[0].DeployedServers[0].Host = "different.example"
	cached, _ = a.GetCachedRouteTrafficStats("a")
	if len(cached) != 0 {
		t.Fatal("snapshot for old server address reused")
	}
	a.vaultLocked = true
	if _, err := a.GetCachedRouteTrafficStats("a"); err == nil {
		t.Fatal("locked vault exposed cached stats")
	}
}

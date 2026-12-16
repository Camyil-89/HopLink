package desktop

import "testing"

func TestSharedEntryRoutePorts(t *testing.T) {
	entry := Server{ID: "shared", Host: "192.0.2.1", SSHPort: 22}
	cfg := AppConfig{ActiveRouteID: "a", Port: 22033, Routes: []Route{{ID: "a", Index: 1}, {ID: "b", Index: 2, Port: 22034, DeployedServers: []Server{entry}}}}
	if err := validateSharedRoutePorts(cfg, []Server{entry}); err != nil {
		t.Fatal(err)
	}
	cfg.Port = 22034
	entry.SSHPort = 2222
	if validateSharedRoutePorts(cfg, []Server{entry}) == nil {
		t.Fatal("different SSH ports hid a UDP listener collision")
	}
	cfg.Port = 22035
	cfg.Routes[1].ChainMode = ChainModeCascade
	cfg.Routes[1].CascadeWarpEnabled = true
	if validateSharedRoutePorts(cfg, []Server{entry}) == nil {
		t.Fatal("legacy WARP listener collision ignored")
	}
}

func TestWarpPortsAvoidAdjacentRoutes(t *testing.T) {
	cfg := AppConfig{ActiveRouteID: "a", Port: 22033, Routes: []Route{{ID: "a", Port: 22033}, {ID: "b", Port: 22034, CascadeWarpEnabled: true, CascadeWarpLocalPort: 40000}}}
	first := allocateWarpLocalPort(cfg)
	if first != 40001 {
		t.Fatalf("allocated %d", first)
	}
	cfg.Routes[0].CascadeWarpLocalPort = first
	cfg.ActiveRouteID = "b"
	cfg.Port = 22034
	cfg.CascadeWarpLocalPort = 40000
	if second := allocateWarpLocalPort(cfg); second != 40000 || second == first {
		t.Fatalf("allocated %d", second)
	}
}

func TestCascadeKeepsDualStackListenerAndHostnames(t *testing.T) {
	cfg := AppConfig{Port: 22033, ChainMode: ChainModeCascade, ObfsType: "salamander", SNI: "www.cloudflare.com"}
	args := routeNodeArgs(cfg, []Server{{Host: "entry.example"}, {Host: "exit.example"}}, 0, "/opt/route")
	if !containsAll(args, "-hy2-listen :22033", "-cascade-next exit.example:22033", "-hy2-obfs salamander") {
		t.Fatal(args)
	}
}

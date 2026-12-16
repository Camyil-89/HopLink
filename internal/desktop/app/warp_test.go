package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type warpRegistrationTransport struct{ calls int }

func (tr *warpRegistrationTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.URL.Path != "/v0a4005/reg" {
		return nil, fmt.Errorf("unexpected WARP request")
	}
	tr.calls++
	body := fmt.Sprintf(`{"id":"device-%d","token":"token-%d"}`, tr.calls, tr.calls)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
}

func TestEveryWarpApplyRegistersNewCredentials(t *testing.T) {
	previous := releaseClient
	tr := &warpRegistrationTransport{}
	releaseClient = &http.Client{Transport: tr}
	t.Cleanup(func() { releaseClient = previous })
	a := &App{config: AppConfig{ActiveRouteID: "first", Routes: []Route{{ID: "first"}, {ID: "second", CascadeWarpToken: "other-token"}}}, vaultKey: make([]byte, 32), vaultSalt: []byte("0123456789abcdef"), configPath: filepath.Join(t.TempDir(), "settings.json")}
	first, err := a.ensureWarpCredentials(context.Background(), a.config)
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.ensureWarpCredentials(context.Background(), first)
	if err != nil {
		t.Fatal(err)
	}
	if tr.calls != 2 || first.CascadeWarpToken == second.CascadeWarpToken || first.CascadeWarpDeviceID == second.CascadeWarpDeviceID || first.CascadeWarpPrivateKey == second.CascadeWarpPrivateKey {
		t.Fatal("repeated application reused WARP identity")
	}
	if second.Routes[1].CascadeWarpToken != "other-token" {
		t.Fatal("another route was modified")
	}
}

func TestRouteSwitchAndCreationKeepWarpProfilesSeparate(t *testing.T) {
	a := &App{config: AppConfig{ActiveRouteID: "first", Routes: []Route{
		{ID: "first", Index: 1, CascadeWarpEnabled: true, CascadeWarpDeviceID: "device-a", CascadeWarpToken: "token-a", CascadeWarpPrivateKey: "key-a"},
		{ID: "second", Index: 2, CascadeWarpEnabled: true, CascadeWarpDeviceID: "device-b", CascadeWarpToken: "token-b", CascadeWarpPrivateKey: "key-b"},
	}}, vaultKey: make([]byte, 32), vaultSalt: []byte("0123456789abcdef"), configPath: filepath.Join(t.TempDir(), "settings.json")}
	a.loadActiveRouteLocked()
	for _, id := range []string{"second", "first", "second"} {
		cfg, err := a.SelectRoute(id)
		if err != nil {
			t.Fatal(err)
		}
		want := "token-a"
		if id == "second" {
			want = "token-b"
		}
		if cfg.CascadeWarpToken != want {
			t.Fatal("route inherited another route's token")
		}
	}
	cfg, err := a.CreateRoute("third")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CascadeWarpToken != "" || cfg.CascadeWarpDeviceID != "" || cfg.CascadeWarpPrivateKey != "" {
		t.Fatal("new route inherited WARP credentials")
	}
}

func TestWarpConfigReservedBytes(t *testing.T) {
	var account warpAccountConfig
	if err := json.Unmarshal([]byte(`{"client_id":"AQID","interface":{"addresses":{"v4":"172.16.0.2"}},"peers":[{"public_key":"test","endpoint":{"v4":"192.0.2.1:2408"}}]}`), &account); err != nil {
		t.Fatal(err)
	}
	data, port, _, err := marshalWarpXrayConfig(AppConfig{Port: 22033}, "192.0.2.2:22033", account)
	if err != nil {
		t.Fatal(err)
	}
	var profile struct {
		Outbounds []struct {
			Settings struct {
				Reserved []int            `json:"reserved"`
				Peers    []map[string]any `json:"peers"`
			} `json:"settings"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(data, &profile); err != nil {
		t.Fatal(err)
	}
	settings := profile.Outbounds[0].Settings
	if port != 22034 || !reflect.DeepEqual(settings.Reserved, []int{1, 2, 3}) {
		t.Fatalf("port=%d reserved=%v", port, settings.Reserved)
	}
	if _, ok := settings.Peers[0]["reserved"]; ok {
		t.Fatal("reserved belongs to WireGuard settings, not peer")
	}
}

func TestWarpDisabledStateIsExplicit(t *testing.T) {
	for _, value := range []any{AppConfig{}, Route{}} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"cascadeWarpEnabled":false`) {
			t.Fatal("disabled WARP state is omitted from response")
		}
	}
}

func TestSwitchFromWarpRestoresTransports(t *testing.T) {
	order := []Server{{Host: "192.0.2.1"}, {Host: "192.0.2.2"}}
	cfg := AppConfig{Port: 22033, ChainMode: ChainModeCascade, CascadeWarpEnabled: true}
	if !containsAll(routeNodeArgs(cfg, order, 0, "/opt/route"), "-cascade-warp-proxy 127.0.0.1:22034") {
		t.Fatal("WARP proxy missing")
	}
	cfg.CascadeWarpEnabled = false
	if containsAll(routeNodeArgs(cfg, order, 0, "/opt/route"), "-cascade-warp-proxy") {
		t.Fatal("WARP proxy remains after disabling")
	}
	cfg.ChainMode = "udp-relay"
	for _, transport := range []string{"udp", "ssh", "ws"} {
		cfg.RelayTransport = transport
		args := routeNodeArgs(cfg, order, 0, "/opt/route")
		if containsAll(args, "-cascade-warp-proxy") {
			t.Fatalf("WARP remains in %s", transport)
		}
		if transport == "udp" {
			if !containsAll(args, "-f 192.0.2.2:22033") {
				t.Fatal(args)
			}
		} else if !containsAll(args, "-relay-transport "+transport) {
			t.Fatal(args)
		}
	}
}

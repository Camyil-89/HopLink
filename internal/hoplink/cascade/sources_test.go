package cascade

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseSourceRules(t *testing.T) {
	for _, text := range []string{
		`[{"hostname":"192.0.2.0/24","ip":""},{"hostname":"vk.com","ip":"203.0.113.4"},{"hostname":"2001:db8::/32","ip":""}]`,
		`["192.0.2.0/24","vk.com","203.0.113.4","2001:db8::/32"]`,
		"# list\n192.0.2.0/24\nvk.com\n203.0.113.4\n2001:db8::/32\n",
	} {
		rules, err := ParseSourceRules([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		m, err := LoadPatternsFromText(strings.Join(rules, "\n"))
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range []string{"192.0.2.42", "api.vk.com", "203.0.113.4", "2001:db8::1"} {
			if !m.Match(host) {
				t.Errorf("missing %s", host)
			}
		}
		if m.Match("notvk.com") || m.Match("192.0.3.42") {
			t.Fatal("unexpected match")
		}
	}
	for _, text := range []string{`[]`, `[{}]`, `[42]`, `[{"hostname":"vk.com","ip":"bad"}]`, `[`, `<html>error</html>`, `{"rules":[]}`, "https://example.com/nested", "payload:", "not a domain"} {
		if _, err := ParseSourceRules([]byte(text)); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}

func TestSourceDownloadCacheAndRefresh(t *testing.T) {
	var fail atomic.Bool
	var version atomic.Int32
	version.Store(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			http.Redirect(w, r, "/list", http.StatusFound)
			return
		}
		if fail.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, `[{"hostname":"192.0.%d.0/24","ip":""}]`, version.Load())
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "rules.txt")
	text := "domain:manual.example\n" + srv.URL + "/latest\n"
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	// Draft validation must not download or compile URLs as regexps.
	draft, err := LoadPatternsFromText(text)
	if err != nil || draft.RuleCount() != 1 {
		t.Fatalf("draft: %v %v", draft, err)
	}
	m, err := LoadPatternsFile(file)
	if err != nil || !m.Match("192.0.1.8") || !m.Match("manual.example") {
		t.Fatalf("initial: %v", err)
	}
	fail.Store(true)
	m, err = LoadPatternsFile(file)
	if err != nil || !m.Match("192.0.1.8") {
		t.Fatalf("cache fallback: %v", err)
	}
	if _, err := refreshPatternsFile(context.Background(), file); err == nil {
		t.Fatal("refresh must report failure")
	}
	if cold, err := loadSourcePatterns(context.Background(), srv.URL, filepath.Join(t.TempDir(), "missing"), true); err != nil || cold.HasRules() || !cold.pendingSources {
		t.Fatalf("cold start must continue and schedule retry: %+v %v", cold, err)
	}
	fail.Store(false)
	version.Store(2)
	m, err = refreshPatternsFile(context.Background(), file)
	if err != nil || !m.Match("192.0.2.8") || m.Match("192.0.1.8") {
		t.Fatalf("refresh: %v", err)
	}
	router := newEntryRouter("next", m, Matcher{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fail.Store(true)
	done := make(chan struct{})
	go func() { router.refreshSources(ctx, file, "", time.Millisecond); close(done) }()
	time.Sleep(10 * time.Millisecond)
	if !router.localForAddr("192.0.2.8", "") {
		t.Fatal("failed update discarded old rules")
	}
	fail.Store(false)
	version.Store(3)
	deadline := time.Now().Add(time.Second)
	for !router.localForAddr("192.0.3.8", "") {
		if time.Now().After(deadline) {
			t.Fatal("background refresh not applied")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}

func TestSourceURLValidation(t *testing.T) {
	for _, raw := range []string{"https://", "https://user:pass@example.com/list", "file:///etc/passwd", "https://example.com/list#fragment"} {
		if err := validateSourceURL(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestColdStartDownloadsAndAppliesRulesWithoutRestart(t *testing.T) {
	var state atomic.Int32
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch state.Load() {
		case 0:
			http.Error(w, "offline", http.StatusServiceUnavailable)
		case 1:
			fmt.Fprint(w, `[{"hostname":"192.0.2.0/24","ip":""},{"hostname":"vk.com","ip":""}]`)
		case 2:
			fmt.Fprint(w, `[{"hostname":"198.51.100.0/24","ip":""},{"hostname":"new.example","ip":""}]`)
		case 3:
			fmt.Fprint(w, `<html>temporary error</html>`)
		}
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "rules.txt")
	if err := os.WriteFile(file, []byte(srv.URL), 0600); err != nil {
		t.Fatal(err)
	}
	initial, err := LoadPatternsFile(file)
	if err != nil || initial.HasRules() || !initial.pendingSources {
		t.Fatalf("start without source: %v", err)
	}
	router := newEntryRouter("next:443", initial, Matcher{}, newChainOutbound(nil))
	if router.useDirect("192.0.2.42:443") || router.Check(false, "") {
		t.Fatal("unloaded source must not match")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { router.refreshSources(ctx, file, "", 5*time.Millisecond); close(done) }()
	defer func() { cancel(); <-done }()
	wait := func(label string, condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !condition() {
			if time.Now().After(deadline) {
				t.Fatalf("timeout: %s", label)
			}
			time.Sleep(time.Millisecond)
		}
	}
	// No process/router restart: source becomes available after starting empty.
	state.Store(1)
	wait("first download", func() bool { return router.useDirect("192.0.2.42:443") })
	if !router.Check(false, "") || !router.Check(true, "") || !router.localForAddr("api.vk.com", "") || !router.localForAddr("203.0.113.1", "api.vk.com") {
		t.Fatal("downloaded rules must enable IP, domain and SNI routing")
	}
	// UDP uses the same freshly installed rules.
	addr := "192.0.2.42:443"
	if _, err := router.UDP(nil, &addr); err != nil || !router.useDirect(addr) {
		t.Fatal("downloaded IP rule not applied to UDP")
	}
	state.Store(2)
	wait("replacement", func() bool { return router.useDirect("198.51.100.42:443") })
	if router.useDirect("192.0.2.42:443") || router.localForAddr("api.vk.com", "") || !router.localForAddr("203.0.113.1", "sub.new.example") {
		t.Fatal("new list must add and remove rules")
	}
	// Invalid HTTP 200 responses must not discard the current list or its cache.
	state.Store(3)
	before := requests.Load()
	wait("failed refresh", func() bool { return requests.Load() > before+2 })
	if !router.useDirect("198.51.100.42:443") {
		t.Fatal("bad response discarded working rules")
	}
	restarted, err := LoadPatternsFile(file)
	if err != nil || !restarted.Match("198.51.100.42") || restarted.Match("192.0.2.42") {
		t.Fatalf("restart must restore last valid cache: %v", err)
	}
	// The same router also recovers after a later failure.
	state.Store(1)
	wait("recovery", func() bool { return router.useDirect("192.0.2.42:443") })
}

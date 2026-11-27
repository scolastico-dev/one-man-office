package pluginmanager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/db"
	"github.com/scolastico-dev/one-man-office/internal/plugins"
)

// mcpRun is the shipped pushover and pushover-mcp plugins, installed and
// loaded in one plugin runtime whose HTTP client is the fake Pushover's.
type mcpRun struct {
	t    *testing.T
	m    *plugins.Manager
	fake *fakePushover
}

func newMCPRun(t *testing.T, mcpConfig map[string]any, only ...string) *mcpRun {
	t.Helper()
	fake := newFakePushover(t)
	e := newEnv(t)
	repo := shippedRepo(t)
	push := shipped(repo, "pushover", "pushover")
	push.Config = map[string]any{"user_key": testUserKey, "app_token": testAppToken, "api_url": fake.srv.URL + "/1/messages.json", "max_per_hour": 2}
	agents := shipped(repo, "pushover-mcp", "pushover-mcp")
	agents.Config = mcpConfig
	list := []api.PluginSettings{}
	for _, s := range []api.PluginSettings{push, agents} {
		if len(only) > 0 && s.Name != only[0] {
			continue
		}
		out, _, err := e.install(s)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, out)
	}
	d, err := db.Open(filepath.Join(t.TempDir(), "omo.db"))
	if err != nil {
		t.Fatal(err)
	}
	m := plugins.New(plugins.Options{Root: e.root, DB: d, HTTP: fake.client(), Socket: func() string { return "" }})
	t.Cleanup(func() {
		m.Close()
		_ = d.Close()
	})
	errs := m.Load(list)
	if len(only) == 0 && len(errs) > 0 {
		t.Fatalf("load: %v", errs)
	}
	return &mcpRun{t: t, m: m, fake: fake}
}

func (r *mcpRun) notify(args map[string]any) string {
	r.t.Helper()
	res, err := r.m.CallMCPAction(r.t.Context(), "pushover-mcp", "notify", args, map[string]any{"kind": "external"})
	if err != nil {
		r.t.Fatalf("notify %v: %v", args, err)
	}
	return res.Message
}

func TestPushoverMCPSendsThroughPushover(t *testing.T) {
	r := newMCPRun(t, nil)
	var found *plugins.MCPAction
	for _, a := range r.m.MCPActions() {
		if a.ToolName() == "plugin.pushover-mcp.notify" {
			found = &a
		}
	}
	if found == nil || found.Audience != plugins.AudienceExternal {
		t.Fatalf("by default only agents started outside of omo are offered the action: %+v", found)
	}
	done := make(chan string, 1)
	go func() {
		done <- r.notify(map[string]any{"message": "build finished", "title": "CI", "url": "https://example.com/run/1", "priority": 1})
	}()
	form := r.fake.next(t)
	if got := <-done; got != "Sent." {
		t.Fatalf("answer %q", got)
	}
	for k, v := range map[string]string{"token": testAppToken, "user": testUserKey, "title": "CI", "message": "build finished", "priority": "1", "url": "https://example.com/run/1"} {
		if form.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, form.Get(k), v)
		}
	}
}

func TestPushoverMCPDefaultsAndLimits(t *testing.T) {
	r := newMCPRun(t, nil)
	run := func(args map[string]any) (string, int) {
		before := r.fake.count()
		out := make(chan string, 1)
		go func() { out <- r.notify(args) }()
		msg := <-out
		return msg, r.fake.count() - before
	}
	// The title and priority default; an address that is no http(s) one is
	// dropped; a priority past the emergency level is held at 1.
	if msg, n := run(map[string]any{"message": "hi", "url": "javascript:alert(1)"}); msg != "Sent." || n != 1 {
		t.Fatalf("first: %q, %d", msg, n)
	}
	form := <-r.fake.got
	if form.Get("title") != "omo: a message from an agent" || form.Get("priority") != "0" || form.Has("url") {
		t.Fatalf("form %v", form)
	}
	// An answer that is not 2xx is the outcome, not an error.
	r.fake.answer(500, "{}")
	if msg, n := run(map[string]any{"message": "again"}); !strings.Contains(msg, "Not sent: Pushover answered with status 500") || n != 1 {
		t.Fatalf("failure: %q, %d", msg, n)
	}
	<-r.fake.got
	// max_per_hour is 2: the third message of the hour does not go out.
	if msg, n := run(map[string]any{"message": "third"}); !strings.Contains(msg, "Not sent: 2 notifications went out this hour") || n != 0 {
		t.Fatalf("cap: %q, %d", msg, n)
	}
	// The schema keeps arguments out that Pushover would take as something else.
	for _, args := range []map[string]any{{}, {"message": ""}, {"message": "x", "priority": 2}, {"message": "x", "extra": 1}, {"message": strings.Repeat("x", 1025)}} {
		if _, err := r.m.CallMCPAction(t.Context(), "pushover-mcp", "notify", args, nil); err == nil || !strings.Contains(err.Error(), "invalid arguments") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestPushoverMCPAudienceConfiguration(t *testing.T) {
	for config, want := range map[string]string{"omo": plugins.AudienceOmo, "all": plugins.AudienceAll, "external": plugins.AudienceExternal} {
		r := newMCPRun(t, map[string]any{"audience": config})
		got := ""
		for _, a := range r.m.MCPActions() {
			if a.Plugin == "pushover-mcp" {
				got = a.Audience
			}
		}
		if got != want {
			t.Errorf("audience=%s: %q, want %q", config, got, want)
		}
	}
}

func TestPushoverMCPNeedsPushover(t *testing.T) {
	r := newMCPRun(t, nil, "pushover-mcp")
	if len(r.m.MCPActions()) != 0 {
		t.Fatal("pushover-mcp runs without the pushover plugin")
	}
	for _, i := range r.m.Infos() {
		if i.Name == "pushover-mcp" && (i.State != plugins.StateInvalid || !strings.Contains(i.Message, "pushover")) {
			t.Fatalf("info %+v", i)
		}
	}
}

// A pushover plugin from before the send action answers with a way forward.
func TestPushoverMCPWithAnOldPushover(t *testing.T) {
	fake := newFakePushover(t)
	e := newEnv(t)
	agents := shipped(shippedRepo(t), "pushover-mcp", "pushover-mcp")
	out, _, err := e.install(agents)
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(e.root, "pushover")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "plugin.json"), []byte(`{"name":"pushover","version":"2.1.0","hooks":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(t.TempDir(), "omo.db"))
	if err != nil {
		t.Fatal(err)
	}
	m := plugins.New(plugins.Options{Root: e.root, DB: d, HTTP: fake.client(), Socket: func() string { return "" }})
	t.Cleanup(func() {
		m.Close()
		_ = d.Close()
	})
	if errs := m.Load([]api.PluginSettings{{Name: "pushover", Enabled: true}, out}); len(errs) > 0 {
		t.Fatalf("load: %v", errs)
	}
	res, err := m.CallMCPAction(t.Context(), "pushover-mcp", "notify", map[string]any{"message": "hi"}, nil)
	if err != nil || !strings.Contains(res.Message, "too old") || !strings.Contains(res.Message, "Update it") || fake.count() != 0 {
		t.Fatalf("answer %q, %v", res.Message, err)
	}
}

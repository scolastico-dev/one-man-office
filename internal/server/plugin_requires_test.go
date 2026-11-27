package server

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/mcpserver"
	"github.com/scolastico-dev/one-man-office/internal/pluginmanager"
	"github.com/scolastico-dev/one-man-office/internal/plugins"
)

// requireServer is a test server whose plugin list names the official
// plugins base, notes (requires base, adds the MCP action send) and orphan
// (requires ghost, which no list names).
func requireServer(t *testing.T) (*Server, *browser, *listRepo) {
	t.Helper()
	isolateGit(t)
	s := newTestServer(t)
	b := newBrowser(t, s)
	r := newListRepo(t)
	r.publish(map[string]string{
		"plugins/index.yaml": `plugins:
  - name: base
    tag: official
    description: Base.
    path: plugins/base
  - name: notes
    tag: official
    description: Notes.
    path: plugins/notes
  - name: orphan
    tag: official
    description: Orphan.
    path: plugins/orphan
  - name: chain
    tag: official
    description: Chain.
    path: plugins/chain
  - name: mid
    tag: official
    description: Mid.
    path: plugins/mid
`,
		"plugins/plain/plugin.json": `{"name":"notes","version":"0.1.0","hooks":[]}`,
		"plugins/chain/plugin.json": `{"name":"chain","version":"1.0.0","requires":["mid"],"hooks":[]}`,
		"plugins/mid/plugin.json":   `{"name":"mid","version":"1.0.0","requires":["ghost"],"hooks":[]}`,
		"plugins/base/plugin.json":  `{"name":"base","version":"1.0.0","hooks":[{"event":"manual","name":"echo","description":"Echo","hidden":true,"lua":"echo.lua"}]}`,
		"plugins/base/echo.lua":     `return "echo:" .. tostring(event.data.arguments.text)`,
		"plugins/notes/plugin.json": `{"name":"notes","version":"1.0.0","requires":["base"],
 "hooks":[{"event":"manual","name":"send","description":"Send","hidden":true,"lua":"send.lua"}],
 "mcp_actions":[{"name":"send","description":"Sends a note","action":"send",
  "input_schema":{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}}]}`,
		"plugins/notes/send.lua":     `return assert(omo.call_plugin("base", "echo", {text = event.data.arguments.text}))`,
		"plugins/orphan/plugin.json": `{"name":"orphan","version":"1.0.0","requires":["ghost"],"hooks":[]}`,
	})
	s.opts.PluginCatalog = pluginmanager.CatalogLocation{Source: r.bare, Ref: "main"}
	return s, b, r
}

func TestInstallBringsTheRequiredPlugin(t *testing.T) {
	s, b, _ := requireServer(t)
	resp := asUser(b, s, "POST", "/api/plugins", api.PluginInstall{PluginSettings: api.PluginSettings{Name: "notes", Source: s.opts.PluginCatalog.Source, Subpath: "plugins/notes", Ref: "main"}})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("install: %d %s", resp.StatusCode, respText(t, resp))
	}
	base, ok := s.settings.Plugin("base")
	if !ok || !base.Enabled || base.Subpath != "plugins/base" {
		t.Fatalf("base settings %+v", base)
	}
	for _, name := range []string{"base", "notes"} {
		if st := s.pluginInfo(name).State; st == plugins.StateInvalid || st == plugins.StateNotInstalled {
			t.Fatalf("%s is %s: %s", name, st, s.pluginInfo(name).Message)
		}
	}

	// A connection tied to no agent session is offered the action and
	// calls it; the plugin reaches the plugin it requires.
	cs := viaSocket(t, s, "")
	if got := listToolNames(t, cs); !slices.Equal(got, []string{"plugin.notes.send"}) {
		t.Fatalf("tools %v", got)
	}
	res, err := callTool(cs, "plugin.notes.send", map[string]any{"text": "hi"})
	if err != nil || res.IsError || toolText(res) != "echo:hi" {
		t.Fatalf("call: %v %+v", err, res)
	}
	res, err = callTool(cs, "plugin.notes.send", map[string]any{})
	if err != nil || !res.IsError || !strings.Contains(toolText(res), "invalid arguments") {
		t.Fatalf("call without text: %v %+v", err, res)
	}
}

func TestInstallRefusedWhenARequiredPluginIsUnknown(t *testing.T) {
	s, b, _ := requireServer(t)
	resp := asUser(b, s, "POST", "/api/plugins", api.PluginInstall{PluginSettings: api.PluginSettings{Name: "orphan", Source: s.opts.PluginCatalog.Source, Subpath: "plugins/orphan", Ref: "main"}})
	wantStatus(t, resp.StatusCode, http.StatusUnprocessableEntity)
	if text := respText(t, resp); !strings.Contains(text, "ghost") || !strings.Contains(text, `"requires"`) {
		t.Fatalf("answer %s", text)
	}
	if _, ok := s.settings.Plugin("orphan"); ok {
		t.Fatal("settings were written")
	}
	if _, err := os.Stat(filepath.Join(s.opts.Layout.Plugins, "orphan")); !os.IsNotExist(err) {
		t.Fatalf("the tree stayed: %v", err)
	}
}

func TestDisablingARequiredPluginStopsTheActions(t *testing.T) {
	s, b, _ := requireServer(t)
	resp := asUser(b, s, "POST", "/api/plugins", api.PluginInstall{PluginSettings: api.PluginSettings{Name: "notes", Source: s.opts.PluginCatalog.Source, Subpath: "plugins/notes", Ref: "main"}})
	wantStatus(t, resp.StatusCode, http.StatusCreated)
	base, _ := s.settings.Plugin("base")
	base.Enabled = false
	if err := s.settings.PutPluginIf(base.Revision, base); err != nil {
		t.Fatal(err)
	}
	s.waitSettingsEvents(t.Context())
	s.reloadPlugins(false)
	if got := listToolNames(t, viaSocket(t, s, "")); len(got) != 0 {
		t.Fatalf("tools %v", got)
	}
	if info := s.pluginInfo("notes"); info.State != plugins.StateInvalid || !strings.Contains(info.Message, "base") {
		t.Fatalf("notes %+v", info)
	}
}

func TestAudienceDecidesWhoIsOffered(t *testing.T) {
	agent := mcpserver.Identity{Class: mcpserver.ClassAgent}
	external := mcpserver.Identity{Class: mcpserver.ClassUser}
	for _, c := range []struct {
		audience        string
		agent, external bool
	}{
		{plugins.AudienceExternal, false, true},
		{plugins.AudienceOmo, true, false},
		{plugins.AudienceAll, true, true},
		{"", false, true},
	} {
		if audienceFits(c.audience, agent) != c.agent || audienceFits(c.audience, external) != c.external {
			t.Errorf("audience %q: agent %v external %v", c.audience, audienceFits(c.audience, agent), audienceFits(c.audience, external))
		}
	}
}

func notesInstall(s *Server, sub string) api.PluginInstall {
	return api.PluginInstall{PluginSettings: api.PluginSettings{Name: "notes", Source: s.opts.PluginCatalog.Source, Subpath: sub, Ref: "main", Enabled: true}, Acknowledge: api.PluginCommunity}
}

// Changing a plugin's folder to one that needs a missing plugin installs it
// without waiting on the tree lock the reinstall holds.
func TestPutReinstallInstallsANewRequirement(t *testing.T) {
	s, b, _ := requireServer(t)
	resp := asUser(b, s, "POST", "/api/plugins", notesInstall(s, "plugins/plain"))
	wantStatus(t, resp.StatusCode, http.StatusCreated)
	if _, ok := s.settings.Plugin("base"); ok {
		t.Fatal("base installed early")
	}
	resp = asUser(b, s, "PUT", "/api/plugins/notes", notesInstall(s, "plugins/notes"))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put: %d %s", resp.StatusCode, respText(t, resp))
	}
	if _, ok := s.settings.Plugin("base"); !ok {
		t.Fatal("base was not installed")
	}
	if st := s.pluginInfo("notes").State; st == plugins.StateInvalid {
		t.Fatalf("notes invalid: %s", s.pluginInfo("notes").Message)
	}
}

// A put whose new tree needs an unknown plugin changes nothing.
func TestPutReinstallRefusedKeepsTheTree(t *testing.T) {
	s, b, _ := requireServer(t)
	wantStatus(t, asUser(b, s, "POST", "/api/plugins", notesInstall(s, "plugins/plain")).StatusCode, http.StatusCreated)
	resp := asUser(b, s, "PUT", "/api/plugins/notes", notesInstall(s, "plugins/orphan"))
	wantStatus(t, resp.StatusCode, http.StatusUnprocessableEntity)
	if cur, _ := s.settings.Plugin("notes"); cur.Subpath != "plugins/plain" || s.pluginInfo("notes").Version != "0.1.0" {
		t.Fatalf("settings %+v, info %+v", cur, s.pluginInfo("notes"))
	}
}

// An update whose new version needs an unknown plugin is refused and leaves
// the working version in place.
func TestRefusedUpdateKeepsTheWorkingVersion(t *testing.T) {
	s, b, r := requireServer(t)
	wantStatus(t, asUser(b, s, "POST", "/api/plugins", notesInstall(s, "plugins/notes")).StatusCode, http.StatusCreated)
	if v := s.pluginInfo("notes").Version; v != "1.0.0" {
		t.Fatalf("version %s", v)
	}
	r.publish(map[string]string{"plugins/notes/plugin.json": `{"name":"notes","version":"2.0.0","requires":["ghost"],"hooks":[]}`})
	resp := asUser(b, s, "POST", "/api/plugins/notes/update", api.PluginUpdate{})
	wantStatus(t, resp.StatusCode, http.StatusUnprocessableEntity)
	if info := s.pluginInfo("notes"); info.Version != "1.0.0" || info.State == plugins.StateInvalid {
		t.Fatalf("notes %+v", info)
	}
}

// A requirement of a requirement counts: nothing stays installed when the
// chain ends at an unknown plugin, and trying again gives the same answer.
func TestChainOfRequirementsIsCheckedAndRolledBack(t *testing.T) {
	s, b, _ := requireServer(t)
	for range 2 {
		resp := asUser(b, s, "POST", "/api/plugins", api.PluginInstall{PluginSettings: api.PluginSettings{Name: "chain", Source: s.opts.PluginCatalog.Source, Subpath: "plugins/chain", Ref: "main"}})
		wantStatus(t, resp.StatusCode, http.StatusUnprocessableEntity)
		if text := respText(t, resp); !strings.Contains(text, "ghost") {
			t.Fatalf("answer %s", text)
		}
		for _, name := range []string{"chain", "mid"} {
			if _, ok := s.settings.Plugin(name); ok {
				t.Fatalf("%s has settings", name)
			}
			if _, err := os.Stat(filepath.Join(s.opts.Layout.Plugins, name)); !os.IsNotExist(err) {
				t.Fatalf("%s tree stays: %v", name, err)
			}
		}
	}
}

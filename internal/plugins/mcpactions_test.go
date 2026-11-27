package plugins

import (
	"encoding/json"
	"strings"
	"testing"
)

const mcpManifest = `{
 "name":"notes",
 "default_config":{"who":"omo"},
 "hooks":[
  {"event":"manual","name":"send","description":"Send","lua":"send.lua"},
  {"event":"manual","name":"per-ticket","description":"T","scope":"ticket","lua":"send.lua"}
 ],
 "requires":["base"],
 "mcp_actions":[{"name":"send","description":"Sends a note","action":"send","audience_config":"who",
  "input_schema":{"type":"object","properties":{"text":{"type":"string"}},"required":["text"],"additionalProperties":false}}]
}`

func TestMCPActionManifest(t *testing.T) {
	m, err := ParseManifest([]byte(mcpManifest))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Requires) != 1 || m.Requires[0] != "base" || m.MCPActions[0].Audience != AudienceExternal {
		t.Fatalf("manifest = %+v", m)
	}
	bare, err := ParseManifest([]byte(`{"hooks":[{"event":"manual","name":"a","description":"A","lua":"a.lua"}],"mcp_actions":[{"name":"a","description":"A","action":"a"}]}`))
	if err != nil || string(bare.MCPActions[0].InputSchema) != `{"type":"object"}` {
		t.Fatalf("defaults: %+v, %v", bare, err)
	}
	for _, tc := range []struct{ old, new, want string }{
		{`"requires":["base"]`, `"requires":["base","base"]`, "twice"},
		{`"requires":["base"]`, `"requires":["../x"]`, "not a plugin name"},
		{`"requires":["base"]`, `"requires":["notes"]`, "itself"},
		{`"requires":["base"]`, `"requires":null`, "list of plugin names"},
		{`"requires":["base"]`, `"requires":[{"name":"x"}]`, "list of plugin names"},
		{`"name":"send","description":"Sends`, `"name":"a.b","description":"Sends`, "name must be"},
		{`"description":"Sends a note"`, `"description":""`, "description"},
		{`"action":"send"`, `"action":"missing"`, "existing manual hook"},
		{`"action":"send"`, `"action":"per-ticket"`, "scope global"},
		{`"audience_config":"who"`, `"audience_config":"missing"`, "audience_config"},
		{`"audience_config":"who"`, `"audience":"nobody"`, "audience must"},
		{`"audience_config":"who"`, `"typo":1`, "unknown field"},
		{`"audience_config":"who"`, `"audience":null`, "null"},
		{`"type":"object","properties"`, `"type":"string","properties"`, "type"},
		{`"input_schema":{"type":"object","properties":{"text":{"type":"string"}},"required":["text"],"additionalProperties":false}`, `"input_schema":[]`, "input_schema"},
	} {
		t.Run(tc.want+tc.new, func(t *testing.T) {
			_, err := ParseManifest([]byte(strings.Replace(mcpManifest, tc.old, tc.new, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
}

func TestSplitToolName(t *testing.T) {
	a := MCPAction{Plugin: "notes", Name: "send"}
	plugin, name, ok := SplitToolName(a.ToolName())
	if a.ToolName() != "plugin.notes.send" || !ok || plugin != "notes" || name != "send" {
		t.Fatalf("%q %q %q %v", a.ToolName(), plugin, name, ok)
	}
	for _, bad := range []string{"ticket_show", "plugin.", "plugin.x", "plugin..x", "plugin.x."} {
		if _, _, ok := SplitToolName(bad); ok {
			t.Errorf("%q split", bad)
		}
	}
}

func notesEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.plugin("base", `{"name":"base","hooks":[{"event":"manual","name":"echo","description":"Echo","hidden":true,"lua":"echo.lua"}]}`,
		map[string]string{"echo.lua": `return "echo:" .. tostring(event.data.arguments.text) .. ":" .. tostring(event.data.caller.plugin)`})
	e.plugin("notes", mcpManifest, map[string]string{"send.lua": `
if event.data.caller.kind == "plugin" then error("not from a plugin") end
local out, why = omo.call_plugin("base", "echo", {text = event.data.arguments.text})
if not out then error(why) end
return out .. "|" .. event.data.caller.kind`})
	return e
}

func TestMCPActionsListedAndCalled(t *testing.T) {
	e := notesEnv(t)
	e.load(enabled("base", nil), enabled("notes", nil))
	list := e.m.MCPActions()
	if len(list) != 1 || list[0].ToolName() != "plugin.notes.send" || list[0].Audience != AudienceOmo {
		t.Fatalf("actions = %+v", list)
	}
	if info := e.info("notes"); len(info.Requires) != 1 || len(info.MCPActions) != 1 {
		t.Fatalf("info = %+v", info)
	}
	res, err := e.m.CallMCPAction(t.Context(), "notes", "send", map[string]any{"text": "hi"}, map[string]any{"kind": "external"})
	if err != nil || res.Message != "echo:hi:notes|external" {
		t.Fatalf("call = %+v, %v", res, err)
	}
	for _, args := range []map[string]any{{}, {"text": 5}, {"text": "x", "more": 1}} {
		if _, err := e.m.CallMCPAction(t.Context(), "notes", "send", args, nil); err == nil || !strings.Contains(err.Error(), "invalid arguments") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := e.m.CallMCPAction(t.Context(), "notes", "nope", nil, nil); err != ErrUnknownMCPAction {
		t.Errorf("unknown action: %v", err)
	}
}

func TestMCPAudienceFollowsConfiguration(t *testing.T) {
	e := notesEnv(t)
	for config, want := range map[string]string{"external": AudienceExternal, "all": AudienceAll, "omo": AudienceOmo, "bogus": AudienceExternal} {
		e.load(enabled("base", nil), enabled("notes", map[string]any{"who": config}))
		if got := e.m.MCPActions()[0].Audience; got != want {
			t.Errorf("who=%s: audience %s, want %s", config, got, want)
		}
	}
}

func TestRequiredPluginMustBeInstalledAndEnabled(t *testing.T) {
	e := notesEnv(t)
	errs := e.load(enabled("notes", nil))
	if errs["notes"] == nil || !strings.Contains(errs["notes"].Error(), "requires the plugin \"base\"") {
		t.Fatalf("missing: %v", errs["notes"])
	}
	if i := e.info("notes"); i.State != StateInvalid || len(e.m.MCPActions()) != 0 {
		t.Fatalf("a plugin with an unmet requirement runs: %+v", i)
	}
	off := enabled("base", nil)
	off.Enabled = false
	if errs := e.load(off, enabled("notes", nil)); errs["notes"] == nil {
		t.Fatal("a disabled requirement counts")
	}
	if errs := e.load(enabled("base", nil), enabled("notes", nil)); errs["notes"] != nil || e.info("notes").State == StateInvalid {
		t.Fatalf("met requirement: %v", errs)
	}
}

func TestCallPluginReachesRequiredPluginsOnly(t *testing.T) {
	e := notesEnv(t)
	e.plugin("stranger", `{"name":"stranger","hooks":[{"event":"manual","name":"echo","description":"E","lua":"echo.lua"}]}`,
		map[string]string{"echo.lua": `return "stranger"`})
	e.plugin("sneaky", `{"name":"sneaky","hooks":[{"event":"manual","name":"go","description":"G","lua":"go.lua"}]}`,
		map[string]string{"go.lua": `local out, why = omo.call_plugin("stranger", "echo"); return tostring(out) .. "/" .. tostring(why)`})
	e.load(enabled("base", nil), enabled("notes", nil), enabled("stranger", nil), enabled("sneaky", nil))
	got, err := e.m.Trigger(t.Context(), "sneaky", "go", nil)
	if err != nil || got != "nil/call_plugin reaches only plugins this plugin requires" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestMCPActionWireShape(t *testing.T) {
	m, err := ParseManifest([]byte(mcpManifest))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(m.MCPActions[0])
	if !strings.Contains(string(raw), `"audience":"external"`) {
		t.Fatalf("%s", raw)
	}
}

func TestRequirementsAreFollowedThroughDependencies(t *testing.T) {
	e := notesEnv(t)
	// base now requires a plugin nobody installed: base is unusable, so is
	// notes, and notes offers no action.
	e.plugin("base", `{"name":"base","requires":["absent"],"hooks":[{"event":"manual","name":"echo","description":"Echo","hidden":true,"lua":"echo.lua"}]}`,
		map[string]string{"echo.lua": `return "echo"`})
	errs := e.load(enabled("base", nil), enabled("notes", nil))
	if errs["base"] == nil || errs["notes"] == nil || len(e.m.MCPActions()) != 0 {
		t.Fatalf("errs %v, actions %v", errs, e.m.MCPActions())
	}
	// A cycle of requirements runs neither member.
	e.plugin("base", `{"name":"base","requires":["notes"],"hooks":[{"event":"manual","name":"echo","description":"Echo","hidden":true,"lua":"echo.lua"}]}`, nil)
	errs = e.load(enabled("base", nil), enabled("notes", nil))
	if errs["base"] == nil || errs["notes"] == nil {
		t.Fatalf("cycle: %v", errs)
	}
}

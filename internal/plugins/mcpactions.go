package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	lua "github.com/yuin/gopher-lua"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/luabox"
)

// Audiences of an MCP action of a plugin.
const (
	// AudienceExternal offers the action to MCP clients that are not tied
	// to an agent session omo started (programs started outside of omo,
	// personal tokens, OAuth grants). It is the default.
	AudienceExternal = "external"
	// AudienceOmo offers it to the agents omo started.
	AudienceOmo = "omo"
	// AudienceAll offers it to both.
	AudienceAll = "all"
)

const (
	maxRequires       = 16
	maxMCPActions     = 32
	maxMCPDescription = 1000
	maxMCPSchemaBytes = 16 << 10
	// MaxMCPArgumentsBytes bounds the arguments of one call, as JSON.
	MaxMCPArgumentsBytes = 64 << 10
)

// mcpActionName is the name of an MCP action: it ends up in the tool name
// plugin.<plugin>.<name>, so it holds no '.'.
var mcpActionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,47}$`)

func validAudience(a string) bool {
	return a == AudienceExternal || a == AudienceOmo || a == AudienceAll
}

// checkRequires checks the names a manifest requires.
func checkRequires(m *Manifest) error {
	if len(m.Requires) > maxRequires {
		return fmt.Errorf("requires has more than %d entries", maxRequires)
	}
	seen := map[string]bool{}
	for _, name := range m.Requires {
		if !ValidName(name) {
			return fmt.Errorf("requires: %s is not a plugin name", quoted(name))
		}
		if seen[name] {
			return fmt.Errorf("requires: %s is listed twice", quoted(name))
		}
		if name == m.Name {
			return errors.New("requires: a plugin cannot require itself")
		}
		seen[name] = true
	}
	return nil
}

// checkMCPActions checks the declared MCP actions and fills in their
// defaults (the audience, an empty argument schema). actions maps the
// manual hooks by name to their scope.
func checkMCPActions(m *Manifest, actions map[string]string) error {
	if len(m.MCPActions) > maxMCPActions {
		return fmt.Errorf("mcp_actions has more than %d entries", maxMCPActions)
	}
	seen := map[string]bool{}
	for i := range m.MCPActions {
		a := &m.MCPActions[i]
		prefix := fmt.Sprintf("mcp_actions %d: ", i+1)
		if !mcpActionName.MatchString(a.Name) {
			return errors.New(prefix + "name must be 1 to 48 letters, digits, '_' or '-', starting with a letter or digit")
		}
		if seen[a.Name] {
			return errors.New(prefix + "duplicate name")
		}
		seen[a.Name] = true
		if !validLabel(a.Description) || len(a.Description) > maxMCPDescription {
			return errors.New(prefix + "description must be visible text on one line of at most 1000 bytes")
		}
		scope, ok := actions[a.Action]
		if !ok {
			return errors.New(prefix + "action must name an existing manual hook")
		}
		if scope != ScopeGlobal {
			return errors.New(prefix + "action must name a manual hook with scope global")
		}
		if len(a.InputSchema) == 0 {
			a.InputSchema = json.RawMessage(`{"type":"object"}`)
		}
		if err := checkMCPSchema(a.InputSchema); err != nil {
			return errors.New(prefix + "input_schema " + err.Error())
		}
		if a.Audience == "" {
			a.Audience = AudienceExternal
		}
		if !validAudience(a.Audience) {
			return errors.New(prefix + "audience must be external, omo or all")
		}
		if a.AudienceConfig != "" {
			v, ok := m.DefaultConfig[a.AudienceConfig].(string)
			if !ok || !validAudience(v) {
				return errors.New(prefix + "audience_config must name a key of default_config whose value is external, omo or all")
			}
		}
	}
	return nil
}

// checkMCPSchema checks that raw is a JSON Schema of type object that
// compiles.
func checkMCPSchema(raw json.RawMessage) error {
	if len(raw) > maxMCPSchemaBytes {
		return errors.New("is larger than 16 KiB")
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		return errors.New("is not a JSON Schema object")
	}
	if s.Type != "object" {
		return errors.New(`must have "type": "object"`)
	}
	if _, err := s.Resolve(nil); err != nil {
		return errors.New("is not a usable JSON Schema")
	}
	return nil
}

// MCPAction is an action a loaded plugin adds to omo's MCP server, with the
// audience its configuration resolves to.
type MCPAction struct {
	Plugin      string
	Name        string
	Description string
	InputSchema json.RawMessage
	Audience    string
}

// ToolName is the name of the MCP tool: plugin.<plugin>.<name>.
func (a MCPAction) ToolName() string { return ToolPrefix + a.Plugin + "." + a.Name }

// ToolPrefix starts the name of every MCP tool a plugin adds.
const ToolPrefix = "plugin."

// SplitToolName splits plugin.<plugin>.<name>.
func SplitToolName(tool string) (plugin, name string, ok bool) {
	rest, found := strings.CutPrefix(tool, ToolPrefix)
	if !found {
		return "", "", false
	}
	plugin, name, ok = strings.Cut(rest, ".")
	return plugin, name, ok && plugin != "" && name != ""
}

// MCPActions lists the MCP actions of the loaded plugins, by plugin and
// declaration order.
func (m *Manager) MCPActions() []MCPAction {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []MCPAction
	for _, e := range m.entries {
		if e.p == nil {
			continue
		}
		for _, a := range e.manifest.MCPActions {
			out = append(out, MCPAction{
				Plugin: e.settings.Name, Name: a.Name, Description: a.Description,
				InputSchema: a.InputSchema, Audience: resolveAudience(a, e.p.config),
			})
		}
	}
	return out
}

// resolveAudience is the audience of a: its configuration key's value when
// that is a valid audience, else the declared one.
func resolveAudience(a api.PluginMCPAction, config map[string]any) string {
	if a.AudienceConfig != "" {
		if v, ok := config[a.AudienceConfig].(string); ok && validAudience(v) {
			return v
		}
	}
	if a.Audience == "" {
		return AudienceExternal
	}
	return a.Audience
}

// ErrUnknownMCPAction is the error of a call of an action no loaded plugin
// declares.
var ErrUnknownMCPAction = errors.New("no such MCP action")

// CallMCPAction runs the manual hook behind a plugin's MCP action. The
// arguments are checked against the action's schema first. The hook gets
// them as event.data.arguments and who calls as event.data.caller. The
// caller of this method has checked that the audience fits.
func (m *Manager) CallMCPAction(ctx context.Context, plugin, name string, args map[string]any, caller map[string]any) (api.PluginRunResult, error) {
	var act api.PluginMCPAction
	found := false
	m.mu.Lock()
	for _, e := range m.entries {
		if e.p == nil || e.settings.Name != plugin {
			continue
		}
		for _, a := range e.manifest.MCPActions {
			if a.Name == name {
				act, found = a, true
			}
		}
	}
	m.mu.Unlock()
	if !found {
		return api.PluginRunResult{}, ErrUnknownMCPAction
	}
	if args == nil {
		args = map[string]any{}
	}
	if err := validateArguments(act.InputSchema, args); err != nil {
		return api.PluginRunResult{}, err
	}
	return m.triggerAction(ctx, plugin, act.Action, nil, nil, map[string]any{"arguments": args, "caller": caller})
}

// validateArguments checks args against the action's schema.
func validateArguments(schema json.RawMessage, args map[string]any) error {
	raw, err := json.Marshal(args)
	if err != nil || len(raw) > MaxMCPArgumentsBytes {
		return fmt.Errorf("the arguments are larger than %d KiB", MaxMCPArgumentsBytes>>10)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(schema, &s); err != nil {
		return errors.New("the action's input schema cannot be read")
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		return errors.New("the action's input schema cannot be used")
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return errors.New("the arguments are not a JSON object")
	}
	if err := resolved.Validate(generic); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	return nil
}

// luaCallPlugin is omo.call_plugin(plugin, action, arguments): runs the
// global manual hook action of a plugin this plugin requires, with the
// arguments table as event.data.arguments, and returns the hook's message
// (a string), or nil and a phrase.
func (m *Manager) luaCallPlugin(box *luabox.Box, p *plugin) lua.LGFunction {
	return func(L *lua.LState) int {
		target, action := L.CheckString(1), L.CheckString(2)
		if !slices.Contains(p.requires, target) {
			return fail(L, "call_plugin reaches only plugins this plugin requires")
		}
		args := map[string]any{}
		if L.GetTop() >= 3 && L.Get(3) != lua.LNil {
			v, err := luabox.ToGo(L.CheckTable(3))
			obj, ok := v.(map[string]any)
			if err != nil || !ok {
				if arr, isList := v.([]any); isList && len(arr) == 0 {
					obj, ok = map[string]any{}, true
				}
			}
			if !ok {
				return fail(L, "call_plugin takes its arguments as a table with string keys")
			}
			args = obj
		}
		if raw, err := json.Marshal(args); err != nil || len(raw) > MaxMCPArgumentsBytes {
			return fail(L, fmt.Sprintf("the arguments are larger than %d KiB", MaxMCPArgumentsBytes>>10))
		}
		res, err := m.triggerAction(box.Context(), target, action, nil, nil, map[string]any{
			"arguments": args,
			"caller":    map[string]any{"kind": "plugin", "plugin": p.name},
		})
		if err != nil {
			return fail(L, cutRunes(box.Redactor().Clean(err.Error()), maxLogLineRunes))
		}
		L.Push(lua.LString(res.Message))
		return 1
	}
}

// usablePlugins is the set of settings names whose requirements are met:
// the plugin is enabled with a readable manifest, and every plugin it
// requires is in the set too. It is the least such set, so a plugin that
// requires an unusable plugin, directly or through others, and the members
// of a cycle of requirements are left out.
func (m *Manager) usablePlugins(list []api.PluginSettings) map[string]bool {
	needs := map[string][]string{}
	for _, s := range list {
		if !s.Enabled || !ValidName(s.Name) {
			continue
		}
		if man, err := ReadManifest(filepath.Join(m.o.Root, s.Name)); err == nil {
			needs[s.Name] = man.Requires
		}
	}
	usable := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for name, requires := range needs {
			if usable[name] {
				continue
			}
			ok := true
			for _, r := range requires {
				ok = ok && usable[r]
			}
			if ok {
				usable[name] = true
				changed = true
			}
		}
	}
	return usable
}

// unmetRequirement is nil when every plugin man requires is in usable;
// else it names the first that is not. A plugin with an unmet requirement
// does not run.
func unmetRequirement(usable map[string]bool, man Manifest) error {
	for _, name := range man.Requires {
		if !usable[name] {
			return fmt.Errorf("requires the plugin %s, which is not installed, enabled and usable", quoted(name))
		}
	}
	return nil
}

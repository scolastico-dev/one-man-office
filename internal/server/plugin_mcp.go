package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/scolastico-dev/one-man-office/internal/mcpserver"
	"github.com/scolastico-dev/one-man-office/internal/plugins"
)

// pluginMCPActions offers the MCP actions plugins declare (tools named
// plugin.<plugin>.<action>) on /mcp. Who is offered an action follows its
// audience: external for a connection tied to no agent session omo started
// (a program started outside of omo, a personal token, an OAuth grant), omo
// for the agent sessions omo started, all for both. A plugin that is not
// loaded, or whose requirements are not met, offers none.
type pluginMCPActions struct{ s *Server }

func audienceFits(audience string, id mcpserver.Identity) bool {
	switch audience {
	case plugins.AudienceAll:
		return true
	case plugins.AudienceOmo:
		return id.Class == mcpserver.ClassAgent
	default:
		return id.Class != mcpserver.ClassAgent
	}
}

// offered is the action tool, when id is offered it.
func (a pluginMCPActions) offered(id mcpserver.Identity, tool string) (plugins.MCPAction, bool) {
	if a.s.plugins.m == nil {
		return plugins.MCPAction{}, false
	}
	for _, act := range a.s.plugins.m.MCPActions() {
		if act.ToolName() == tool && audienceFits(act.Audience, id) {
			return act, true
		}
	}
	return plugins.MCPAction{}, false
}

func (a pluginMCPActions) Tools(id mcpserver.Identity) []*mcp.Tool {
	if a.s.plugins.m == nil {
		return nil
	}
	var out []*mcp.Tool
	for _, act := range a.s.plugins.m.MCPActions() {
		if !audienceFits(act.Audience, id) {
			continue
		}
		var schema map[string]any
		if json.Unmarshal(act.InputSchema, &schema) != nil || schema == nil {
			continue
		}
		out = append(out, &mcp.Tool{
			Name:        act.ToolName(),
			Description: fmt.Sprintf("%s\n\nAction of the omo plugin `%s`.", act.Description, act.Plugin),
			InputSchema: schema,
		})
	}
	return out
}

func (a pluginMCPActions) Call(ctx context.Context, id mcpserver.Identity, name string, args json.RawMessage) (*mcp.CallToolResult, error) {
	act, ok := a.offered(id, name)
	if !ok {
		return nil, errors.New("this action is not offered to this connection")
	}
	arguments := map[string]any{}
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &arguments); err != nil {
			return nil, errors.New("the arguments are not a JSON object")
		}
	}
	kind := "external"
	if id.Class == mcpserver.ClassAgent {
		kind = "omo"
	}
	ctx, cancel := context.WithTimeout(ctx, pluginActionBound)
	defer cancel()
	res, err := a.s.plugins.m.CallMCPAction(ctx, act.Plugin, act.Name, arguments, map[string]any{"kind": kind, "via": id.Via})
	if err != nil {
		return nil, errors.New(pluginMessage(err.Error()))
	}
	msg := res.Message
	if msg == "" {
		msg = "done"
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: msg}}}, nil
}

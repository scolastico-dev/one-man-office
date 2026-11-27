package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeActions offers plugin.notes.send to the identities its filter lets
// through and records the calls.
type fakeActions struct {
	mu    sync.Mutex
	calls []string
	allow func(Identity) bool
}

func (f *fakeActions) Tools(id Identity) []*mcp.Tool {
	if !f.allow(id) {
		return nil
	}
	return []*mcp.Tool{{Name: "plugin.notes.send", Description: "Sends a note", InputSchema: map[string]any{"type": "object"}}}
}

func (f *fakeActions) Call(_ context.Context, id Identity, name string, args json.RawMessage) (*mcp.CallToolResult, error) {
	if !f.allow(id) {
		return nil, errors.New("not offered")
	}
	f.mu.Lock()
	f.calls = append(f.calls, name+" "+id.Via+" "+string(args))
	f.mu.Unlock()
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "sent"}}}, nil
}

func TestPluginActionsFollowTheIdentity(t *testing.T) {
	f := newFixture()
	acts := &fakeActions{allow: func(id Identity) bool { return id.Class == ClassUser }}
	f.opts.Actions = acts

	user := f.connect(t, noSession)
	if !slices.Contains(toolNames(t, user), "plugin.notes.send") {
		t.Fatalf("tools without a session: %v", toolNames(t, user))
	}
	if res := call(t, user, "plugin.notes.send", map[string]any{"text": "hi"}); res.IsError || text(res) != "sent" {
		t.Fatalf("call: %+v", res)
	}
	if !slices.Equal(acts.calls, []string{`plugin.notes.send pat {"text":"hi"}`}) {
		t.Fatalf("calls %v", acts.calls)
	}

	omoAgent := f.connect(t, agent(audiences[2]))
	if slices.Contains(toolNames(t, omoAgent), "plugin.notes.send") {
		t.Fatal("an agent omo started is offered the action")
	}
	if _, err := omoAgent.CallTool(context.Background(), &mcp.CallToolParams{Name: "plugin.notes.send"}); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("an agent omo started calls it: %v", err)
	}
	if len(acts.calls) != 1 {
		t.Fatalf("calls %v", acts.calls)
	}
}

func TestPluginActionsAbsent(t *testing.T) {
	f := newFixture()
	cs := f.connect(t, noSession)
	if _, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "plugin.notes.send"}); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("without actions: %v", err)
	}
}

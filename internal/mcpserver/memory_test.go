package mcpserver

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/apiclient"
)

func TestMemoryToolsUseSharedCommands(t *testing.T) {
	f := newFixture()
	var saved api.CreateMemory
	removed := false
	memory := func(req api.CreateMemory) api.Memory {
		return api.Memory{ID: "0a1b2c3d4e5f", Title: req.Title, Body: req.Body, Global: req.Global, Projects: append([]string{}, req.Projects...),
			SavedBy: api.MemoryAuthor{Role: api.RoleDeveloper, Name: "dev"}, CreatedAt: time.Unix(0, 0)}
	}
	f.opts.Dispatch = func(id Identity) *apiclient.Client {
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/api/memories" && r.Method == "POST":
				if err := json.NewDecoder(r.Body).Decode(&saved); err != nil {
					t.Error(err)
				}
				w.WriteHeader(http.StatusCreated)
				json.NewEncoder(w).Encode(memory(saved))
			case r.URL.Path == "/api/memories" && r.Method == "GET":
				if r.URL.Query().Get("project") != "global" {
					t.Errorf("list filter %s", r.URL)
				}
				json.NewEncoder(w).Encode(api.MemoryList{Memories: []api.Memory{memory(saved)}})
			case r.URL.Path == "/api/memories/0a1b2c3d4e5f" && r.Method == "GET":
				json.NewEncoder(w).Encode(memory(saved))
			case r.URL.Path == "/api/memories/0a1b2c3d4e5f" && r.Method == "DELETE":
				removed = true
				w.WriteHeader(http.StatusNoContent)
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusNotFound)
			}
		})
		return apiclient.NewWithTransport(apiclient.HandlerTransport(h), id.Session)
	}
	cs := f.connect(t, agent(audiences[2]))
	names := toolNames(t, cs)
	for _, name := range []string{"memory_save", "memory_show", "memory_list", "memory_remove"} {
		if !slices.Contains(names, name) {
			t.Fatalf("tool %s missing", name)
		}
	}
	res := call(t, cs, "memory_save", map[string]any{"title": "Needs db", "body": "run make db", "projects": []string{"api", "ui"}})
	if res.IsError || saved.Title != "Needs db" || saved.Body != "run make db" || len(saved.Projects) != 2 || saved.Global || !strings.Contains(text(res), "0a1b2c3d4e5f") {
		t.Fatalf("save: %+v %s", saved, text(res))
	}
	if bad := call(t, cs, "memory_save", map[string]any{"title": "x", "body": "y"}); !bad.IsError {
		t.Fatal("MCP accepted a memory without a scope")
	}
	if bad := call(t, cs, "memory_save", map[string]any{"title": "x", "body": "y", "global": true, "projects": []string{"api"}}); !bad.IsError {
		t.Fatal("MCP accepted a memory with both scopes")
	}
	if shown := call(t, cs, "memory_show", map[string]any{"id": "0a1b2c3d4e5f"}); shown.IsError || !strings.Contains(text(shown), "run make db") {
		t.Fatalf("show: %s", text(shown))
	}
	if listed := call(t, cs, "memory_list", map[string]any{"global": true}); listed.IsError || listed.StructuredContent == nil {
		t.Fatalf("list: %+v", listed)
	}
	if res := call(t, cs, "memory_remove", map[string]any{"id": "0a1b2c3d4e5f"}); res.IsError || !removed {
		t.Fatalf("remove: %s", text(res))
	}
}

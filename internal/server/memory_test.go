package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/db"
)

func setMemory(t *testing.T, s *Server, b *browser, patch map[string]any) {
	t.Helper()
	wantStatus(t, asUser(b, s, "PATCH", "/api/settings", map[string]any{"memory": patch}).StatusCode, http.StatusOK)
}

func TestMemoryRoutes(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	api1, api2 := addProject(t, s), addProject(t, s)
	dev := liveSession(t, s, api.RoleDeveloper)
	pm := liveSession(t, s, api.RolePM)

	// Fresh home: mode provider, every call refused with a clear message.
	res := socketDo(t, s, "POST", "/api/memories", api.CreateMemory{Title: "t", Body: "b", Global: true}, dev.ID)
	wantStatus(t, res.Code, http.StatusConflict)
	if !strings.Contains(res.Body.String(), "memory module is not set to omo") {
		t.Fatalf("refusal %s", res.Body)
	}
	wantStatus(t, asUser(b, s, "GET", "/api/memories", nil).StatusCode, http.StatusConflict)

	setMemory(t, s, b, map[string]any{"mode": "omo", "max_global": 1, "max_per_project": 2})
	start := lastEventID(t, s)

	// An agent saves, shows, lists and removes.
	res = socketDo(t, s, "POST", "/api/memories", api.CreateMemory{Title: "Needs db", Body: "run make db", Projects: []string{api1, api2}}, dev.ID)
	wantStatus(t, res.Code, http.StatusCreated)
	saved := decodeBody[api.Memory](t, res.Body)
	if saved.SavedBy.Role != api.RoleDeveloper || saved.SavedBy.Name != dev.Name || len(saved.Projects) != 2 {
		t.Fatalf("saved %+v", saved)
	}
	res = socketDo(t, s, "GET", "/api/memories/"+saved.ID, nil, pm.ID)
	wantStatus(t, res.Code, http.StatusOK)
	if got := decodeBody[api.Memory](t, res.Body); got.Body != "run make db" {
		t.Fatalf("show %+v", got)
	}
	wantStatus(t, socketDo(t, s, "GET", "/api/memories/nothere", nil, pm.ID).Code, http.StatusNotFound)

	// The limits: max_global 1, max_per_project 2.
	wantStatus(t, socketDo(t, s, "POST", "/api/memories", api.CreateMemory{Title: "g1", Body: "b", Global: true}, pm.ID).Code, http.StatusCreated)
	res = socketDo(t, s, "POST", "/api/memories", api.CreateMemory{Title: "g2", Body: "b", Global: true}, pm.ID)
	wantStatus(t, res.Code, http.StatusConflict)
	if !strings.Contains(res.Body.String(), "limit of 1 global memories is reached") {
		t.Fatalf("limit %s", res.Body)
	}
	wantStatus(t, socketDo(t, s, "POST", "/api/memories", api.CreateMemory{Title: "p2", Body: "b", Projects: []string{api1}}, dev.ID).Code, http.StatusCreated)
	wantStatus(t, socketDo(t, s, "POST", "/api/memories", api.CreateMemory{Title: "p3", Body: "b", Projects: []string{api1}}, dev.ID).Code, http.StatusConflict)
	res = socketDo(t, s, "POST", "/api/memories", api.CreateMemory{Title: "u", Body: "b", Projects: []string{"unknown/project"}}, dev.ID)
	wantStatus(t, res.Code, http.StatusUnprocessableEntity)

	// The user lists with a project filter and a search, in the browser.
	list := func(query url.Values) []api.Memory {
		resp := asUser(b, s, "GET", "/api/memories?"+query.Encode(), nil)
		wantStatus(t, resp.StatusCode, http.StatusOK)
		return body[api.MemoryList](t, resp).Memories
	}
	if all := list(url.Values{}); len(all) != 3 {
		t.Fatalf("all %+v", all)
	}
	if g := list(url.Values{"project": {"global"}}); len(g) != 1 || g[0].Title != "g1" {
		t.Fatalf("global %+v", g)
	}
	if p := list(url.Values{"project": {api2}}); len(p) != 1 || p[0].ID != saved.ID {
		t.Fatalf("project %+v", p)
	}
	if q := list(url.Values{"q": {"MAKE DB"}}); len(q) != 1 || q[0].ID != saved.ID {
		t.Fatalf("search %+v", q)
	}
	if q := list(url.Values{"project": {api1}, "q": {"needs"}}); len(q) != 1 {
		t.Fatalf("project and search %+v", q)
	}
	shown := asUser(b, s, "GET", "/api/memories/"+saved.ID, nil)
	wantStatus(t, shown.StatusCode, http.StatusOK)
	if got := body[api.Memory](t, shown); got.SavedBy.Name != dev.Name {
		t.Fatalf("user show %+v", got)
	}

	// Removing makes room; both changes were events the browser follows.
	wantStatus(t, socketDo(t, s, "DELETE", "/api/memories/"+saved.ID, nil, dev.ID).Code, http.StatusNoContent)
	wantStatus(t, socketDo(t, s, "DELETE", "/api/memories/"+saved.ID, nil, dev.ID).Code, http.StatusNotFound)
	wantStatus(t, socketDo(t, s, "POST", "/api/memories", api.CreateMemory{Title: "p3", Body: "b", Projects: []string{api1}}, dev.ID).Code, http.StatusCreated)
	evs, err := db.EventsSince(s.db, start, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range evs {
		if strings.HasPrefix(e.Kind, "memory.") {
			kinds = append(kinds, e.Kind)
		}
	}
	if got := strings.Join(kinds, ","); got != "memory.added,memory.added,memory.added,memory.removed,memory.added" {
		t.Fatalf("events %s", got)
	}

	// Switching the mode away refuses again, and keeps what was saved.
	for _, mode := range []string{"off", "provider"} {
		setMemory(t, s, b, map[string]any{"mode": mode})
		wantStatus(t, asUser(b, s, "GET", "/api/memories", nil).StatusCode, http.StatusConflict)
		wantStatus(t, socketDo(t, s, "GET", "/api/memories", nil, dev.ID).Code, http.StatusConflict)
	}
	setMemory(t, s, b, map[string]any{"mode": "omo"})
	if all := list(url.Values{}); len(all) != 3 {
		t.Fatalf("memories after the mode came back: %+v", all)
	}
}

func TestPatchMemorySettings(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	got := body[api.SettingsResponse](t, asUser(b, s, "GET", "/api/settings", nil)).Settings.Memory
	if got.Mode != api.MemoryModeProvider || got.MaxGlobal != 20 || got.MaxPerProject != 20 {
		t.Fatalf("memory settings of a fresh home: %+v", got)
	}
	setMemory(t, s, b, map[string]any{"mode": "omo", "max_global": 5})
	if m := s.settings.General().Memory; m.Mode != "omo" || m.MaxGlobal != 5 || m.MaxPerProject != 20 || !strings.Contains(readFile(t, s, "settings.yaml"), "max_global: 5") {
		t.Fatalf("the patch did not set it: %+v\n%s", m, readFile(t, s, "settings.yaml"))
	}
	for field, patch := range map[string]map[string]any{
		"memory.mode":            {"mode": "always"},
		"memory.max_global":      {"max_global": 0},
		"memory.max_per_project": {"max_per_project": 5000},
	} {
		res := asUser(b, s, "PATCH", "/api/settings", map[string]any{"memory": patch})
		wantStatus(t, res.StatusCode, http.StatusUnprocessableEntity)
		if e := body[errorEnvelope](t, res).Error; e.Details.Field != field {
			t.Errorf("%s: refusal %+v", field, e)
		}
	}
	if m := s.settings.General().Memory; m.Mode != "omo" || m.MaxGlobal != 5 {
		t.Fatalf("a refused patch changed the settings: %+v", m)
	}
}

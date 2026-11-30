package board

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/db"
)

func memoryBoard(t *testing.T, global, perProject int) (*Board, *fakeEnv) {
	t.Helper()
	b, env := newTestBoard(t)
	env.setPolicy(func(p *Policy) {
		p.Memory = api.MemorySettings{Mode: api.MemoryModeOmo, MaxGlobal: global, MaxPerProject: perProject}
	})
	return b, env
}

func saveGlobal(t *testing.T, b *Board, a Actor, title string) api.Memory {
	t.Helper()
	m, err := b.SaveMemory(context.Background(), a, api.CreateMemory{Title: title, Body: "body of " + title, Global: true})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func refusedWith(t *testing.T, err error, code string, contains ...string) {
	t.Helper()
	if err == nil || errCode(err) != code {
		t.Fatalf("error %v, want code %s", err, code)
	}
	for _, c := range contains {
		if !strings.Contains(err.Error(), c) {
			t.Fatalf("error %q lacks %q", err, c)
		}
	}
}

func TestMemoryRefusesEveryCallUnlessModeIsOmo(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{api.MemoryModeProvider, api.MemoryModeOff, ""} {
		b, env := memoryBoard(t, 5, 5)
		m := saveGlobal(t, b, User, "kept")
		env.setPolicy(func(p *Policy) { p.Memory.Mode = mode })
		const say = "memory module is not set to omo"
		_, err := b.SaveMemory(ctx, User, api.CreateMemory{Title: "x", Body: "y", Global: true})
		refusedWith(t, err, api.CodeConflict, say)
		_, err = b.Memory(ctx, User, m.ID)
		refusedWith(t, err, api.CodeConflict, say)
		_, err = b.Memories(ctx, User, MemoryFilter{})
		refusedWith(t, err, api.CodeConflict, say)
		_, err = b.RemoveMemory(ctx, User, m.ID)
		refusedWith(t, err, api.CodeConflict, say)
		// Nothing was deleted by the refusal.
		env.setPolicy(func(p *Policy) { p.Memory.Mode = api.MemoryModeOmo })
		if _, err := b.Memory(ctx, User, m.ID); err != nil {
			t.Fatalf("mode %q: memory gone: %v", mode, err)
		}
	}
}

func TestMemorySaveShowListRemove(t *testing.T) {
	ctx := context.Background()
	b, _ := memoryBoard(t, 5, 5)
	dev := Actor{Role: api.RoleDeveloper, Session: "s1", Name: "developer-edgar", Ticket: 7}
	m, err := b.SaveMemory(ctx, dev, api.CreateMemory{Title: "  Use tabs  ", Body: "tabs, always", Projects: []string{"web", "api", "web"}})
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Use tabs" || m.Global || strings.Join(m.Projects, ",") != "api,web" || len(m.ID) != 12 {
		t.Fatalf("saved %+v", m)
	}
	if m.SavedBy != (api.MemoryAuthor{Role: api.RoleDeveloper, Name: "developer-edgar", Ticket: 7}) || m.CreatedAt.IsZero() {
		t.Fatalf("author %+v at %v", m.SavedBy, m.CreatedAt)
	}
	g := saveGlobal(t, b, User, "global one")
	if !g.Global || g.Projects == nil || len(g.Projects) != 0 {
		t.Fatalf("global %+v", g)
	}
	got, err := b.Memory(ctx, dev, m.ID)
	if err != nil || got.Body != "tabs, always" {
		t.Fatalf("show %+v %v", got, err)
	}
	all, err := b.Memories(ctx, dev, MemoryFilter{})
	if err != nil || len(all) != 2 || all[0].ID != g.ID {
		t.Fatalf("list (newest first) %+v %v", all, err)
	}
	if _, err := b.RemoveMemory(ctx, dev, m.ID); err != nil {
		t.Fatal(err)
	}
	_, err = b.Memory(ctx, dev, m.ID)
	refusedWith(t, err, api.CodeNotFound)
	_, err = b.RemoveMemory(ctx, dev, m.ID)
	refusedWith(t, err, api.CodeNotFound)
	var rows int
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM memory_projects`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("project rows left: %d %v", rows, err)
	}
}

func TestMemoryFilters(t *testing.T) {
	ctx := context.Background()
	b, _ := memoryBoard(t, 5, 5)
	one := saveGlobal(t, b, User, "Release Process")
	two, _ := b.SaveMemory(ctx, User, api.CreateMemory{Title: "api quirk", Body: "Retries use BACKOFF", Projects: []string{"api"}})
	three, _ := b.SaveMemory(ctx, User, api.CreateMemory{Title: "shared", Body: "x", Projects: []string{"api", "ui"}})
	ids := func(f MemoryFilter) string {
		list, err := b.Memories(ctx, User, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range list {
			out = append(out, m.ID)
		}
		return strings.Join(out, ",")
	}
	for name, c := range map[string]struct {
		f    MemoryFilter
		want string
	}{
		"all":            {MemoryFilter{}, strings.Join([]string{three.ID, two.ID, one.ID}, ",")},
		"global":         {MemoryFilter{Project: api.MemoryGlobalFilter}, one.ID},
		"project":        {MemoryFilter{Project: "api"}, three.ID + "," + two.ID},
		"other project":  {MemoryFilter{Project: "ui"}, three.ID},
		"unused project": {MemoryFilter{Project: "web"}, ""},
		"title search":   {MemoryFilter{Search: "release"}, one.ID},
		"body search":    {MemoryFilter{Search: "backoff"}, two.ID},
		"both":           {MemoryFilter{Project: "api", Search: "SHARED"}, three.ID},
		"no match":       {MemoryFilter{Search: "nothing like it"}, ""},
	} {
		if got := ids(c.f); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestMemoryLimits(t *testing.T) {
	ctx := context.Background()
	b, env := memoryBoard(t, 2, 2)
	a := saveGlobal(t, b, User, "g1")
	saveGlobal(t, b, User, "g2")
	_, err := b.SaveMemory(ctx, User, api.CreateMemory{Title: "g3", Body: "b", Global: true})
	refusedWith(t, err, api.CodeConflict, "limit of 2 global memories is reached", "remove a memory that is no longer needed first")
	// Project memories do not count as global ones.
	if _, err := b.SaveMemory(ctx, User, api.CreateMemory{Title: "p1", Body: "b", Projects: []string{"api"}}); err != nil {
		t.Fatal(err)
	}
	// A memory of several projects counts for each; one full project refuses it
	// although the other still has room.
	if _, err := b.SaveMemory(ctx, User, api.CreateMemory{Title: "p2", Body: "b", Projects: []string{"api", "ui"}}); err != nil {
		t.Fatal(err)
	}
	_, err = b.SaveMemory(ctx, User, api.CreateMemory{Title: "p3", Body: "b", Projects: []string{"ui", "api"}})
	refusedWith(t, err, api.CodeConflict, `limit of 2 memories for project "api" is reached`, "remove a memory that is no longer needed first")
	if list, _ := b.Memories(ctx, User, MemoryFilter{Project: "ui"}); len(list) != 1 {
		t.Fatalf("a refused save left a memory: %+v", list)
	}
	if _, err := b.SaveMemory(ctx, User, api.CreateMemory{Title: "p4", Body: "b", Projects: []string{"web"}}); err != nil {
		t.Fatal(err)
	}
	// Removing one makes room again.
	if _, err := b.RemoveMemory(ctx, User, a.ID); err != nil {
		t.Fatal(err)
	}
	saveGlobal(t, b, User, "g3")
	// Lowering a limit deletes nothing and only refuses new memories.
	env.setPolicy(func(p *Policy) { p.Memory.MaxGlobal, p.Memory.MaxPerProject = 1, 1 })
	if all, _ := b.Memories(ctx, User, MemoryFilter{}); len(all) != 5 {
		t.Fatalf("lowering a limit changed the memories: %d", len(all))
	}
	_, err = b.SaveMemory(ctx, User, api.CreateMemory{Title: "g4", Body: "b", Global: true})
	refusedWith(t, err, api.CodeConflict, "limit of 1 global")
	_, err = b.SaveMemory(ctx, User, api.CreateMemory{Title: "p5", Body: "b", Projects: []string{"web"}})
	refusedWith(t, err, api.CodeConflict, "limit of 1 memories")
}

func TestMemoryInputRules(t *testing.T) {
	ctx := context.Background()
	b, _ := memoryBoard(t, 5, 5)
	long := strings.Repeat("x", MaxMemoryTitle+1)
	for name, c := range map[string]struct {
		req  api.CreateMemory
		code string
		text string
	}{
		"empty title":     {api.CreateMemory{Title: "  ", Body: "b", Global: true}, api.CodeValidation, "title"},
		"two lines":       {api.CreateMemory{Title: "a\nb", Body: "b", Global: true}, api.CodeValidation, "one line"},
		"long title":      {api.CreateMemory{Title: long, Body: "b", Global: true}, api.CodeValidation, "title"},
		"empty body":      {api.CreateMemory{Title: "t", Body: " \n", Global: true}, api.CodeValidation, "body"},
		"huge body":       {api.CreateMemory{Title: "t", Body: strings.Repeat("x", MaxMemoryBody+1), Global: true}, api.CodeTooLarge, "body"},
		"no scope":        {api.CreateMemory{Title: "t", Body: "b"}, api.CodeValidation, "global or for at least one project"},
		"both scopes":     {api.CreateMemory{Title: "t", Body: "b", Global: true, Projects: []string{"api"}}, api.CodeValidation, "not both"},
		"unknown project": {api.CreateMemory{Title: "t", Body: "b", Projects: []string{"api", "nope"}}, api.CodeValidation, `project "nope" does not exist`},
	} {
		_, err := b.SaveMemory(ctx, User, c.req)
		if errCode(err) != c.code || !strings.Contains(err.Error(), c.text) {
			t.Errorf("%s: %v, want %s containing %q", name, err, c.code, c.text)
		}
	}
	// A disabled or missing project is still one omo knows.
	if _, err := b.SaveMemory(ctx, User, api.CreateMemory{Title: "t", Body: "b", Projects: []string{"off", "gone"}}); err != nil {
		t.Fatal(err)
	}
	if all, _ := b.Memories(ctx, User, MemoryFilter{}); len(all) != 1 {
		t.Fatalf("refusals stored memories: %d", len(all))
	}
}

func TestMemoryAccess(t *testing.T) {
	ctx := context.Background()
	b, _ := memoryBoard(t, 5, 5)
	_, err := b.SaveMemory(ctx, System, api.CreateMemory{Title: "t", Body: "b", Global: true})
	refusedWith(t, err, api.CodeForbidden)
	for _, role := range []api.Role{api.RoleCEO, api.RolePM, api.RoleDeveloper, api.RoleReviewer, api.RoleUser} {
		a := Actor{Role: role, Name: string(role)}
		m, err := b.SaveMemory(ctx, a, api.CreateMemory{Title: string(role), Body: "b", Global: true})
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if _, err := b.Memory(ctx, a, m.ID); err != nil {
			t.Fatalf("%s show: %v", role, err)
		}
		if _, err := b.Memories(ctx, a, MemoryFilter{}); err != nil {
			t.Fatalf("%s list: %v", role, err)
		}
		if _, err := b.RemoveMemory(ctx, a, m.ID); err != nil {
			t.Fatalf("%s remove: %v", role, err)
		}
	}
	m := saveGlobal(t, b, User, "x")
	_, err = b.RemoveMemory(ctx, System, m.ID)
	refusedWith(t, err, api.CodeForbidden)
}

func TestMemoryEvents(t *testing.T) {
	ctx := context.Background()
	b, _ := memoryBoard(t, 5, 5)
	m, err := b.SaveMemory(ctx, User, api.CreateMemory{Title: "t", Body: "secret body", Projects: []string{"api"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.RemoveMemory(ctx, User, m.ID); err != nil {
		t.Fatal(err)
	}
	// A refused save emits nothing.
	_, _ = b.SaveMemory(ctx, User, api.CreateMemory{Title: "t", Body: "b"})
	evs, err := db.EventsSince(b.db, 0, 100, true)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range evs {
		if strings.HasPrefix(e.Kind, "memory.") {
			kinds = append(kinds, e.Kind)
			var d api.MemoryEventData
			if err := json.Unmarshal([]byte(e.Detail), &d); err != nil || d.ID != m.ID || d.Title != "t" || len(d.Projects) != 1 || strings.Contains(e.Detail, "secret") {
				t.Fatalf("%s data %s (%v)", e.Kind, e.Detail, err)
			}
		}
	}
	if strings.Join(kinds, ",") != "memory.added,memory.removed" {
		t.Fatalf("events %v", kinds)
	}
}

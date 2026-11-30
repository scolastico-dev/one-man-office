package engine

import (
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
)

func (h *harness) setMemoryMode(mode string) {
	h.t.Helper()
	g := h.st.General()
	g.Memory.Mode = mode
	if err := h.st.SetGeneralIf("", g); err != nil {
		h.t.Fatal(err)
	}
}

// memoryWorld saves one global memory, one for each of the two projects and
// one for both, and returns their ids by title.
func (h *harness) memoryWorld() map[string]string {
	h.t.Helper()
	h.setMemoryMode(api.MemoryModeOmo)
	save := func(title string, global bool, projects ...string) {
		h.t.Helper()
		if _, err := h.b.SaveMemory(h.ctx, board.User, api.CreateMemory{Title: title, Body: "text of " + title, Global: global, Projects: projects}); err != nil {
			h.t.Fatal(err)
		}
	}
	save("mem-global", true)
	save("mem-first", false, h.ids[0])
	save("mem-second", false, h.ids[1])
	save("mem-both", false, h.ids[0], h.ids[1])
	list, err := h.b.Memories(h.ctx, board.User, board.MemoryFilter{})
	if err != nil {
		h.t.Fatal(err)
	}
	ids := map[string]string{}
	for _, m := range list {
		ids[m.Title] = m.ID
	}
	return ids
}

func (h *harness) wantMemories(who, prompt string, ids map[string]string, want ...string) {
	h.t.Helper()
	for title, id := range ids {
		listed := strings.Contains(prompt, id+"  "+title+"  (")
		wanted := false
		for _, w := range want {
			wanted = wanted || w == title
		}
		if listed != wanted {
			h.t.Errorf("%s: lists %s = %v, want %v\n%s", who, title, listed, wanted, prompt)
		}
	}
}

func TestMemoryOmoPromptListsTheMemoriesOfTheScope(t *testing.T) {
	h := newHarness(t, withProjects(2))
	ids := h.memoryWorld()

	storyN := h.story("Story", h.ids[0], h.ids[1])
	secondOnly := h.story("Second only", h.ids[1])
	s := int(storyN)
	taskN := h.create(api.CreateTicket{Type: api.TypeTask, Title: "Task", Projects: []string{h.ids[0]}, Story: &s})
	noProject, err := h.b.Create(h.ctx, board.User, api.CreateTicket{Type: api.TypeTask, Title: "Loose"})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		who  string
		a    board.Actor
		want []string
	}{
		{"ceo", board.Actor{Role: api.RoleCEO, Name: "Cleo", Session: "s-ceo"}, []string{"mem-global", "mem-first", "mem-second", "mem-both"}},
		{"pm of a story of both projects", board.Actor{Role: api.RolePM, Ticket: storyN, Name: "Pat", Session: "s-pm"}, []string{"mem-global", "mem-first", "mem-second", "mem-both"}},
		{"pm of a story of one project", board.Actor{Role: api.RolePM, Ticket: secondOnly, Name: "Pam", Session: "s-pm2"}, []string{"mem-global", "mem-second", "mem-both"}},
		{"developer of the task", board.Actor{Role: api.RoleDeveloper, Ticket: taskN, Name: "Dan", Session: "s-dev"}, []string{"mem-global", "mem-first", "mem-both"}},
		{"reviewer of the task", board.Actor{Role: api.RoleReviewer, Ticket: taskN, Name: "Rita", Session: "s-rev", ReviewRound: 1}, []string{"mem-global", "mem-first", "mem-both"}},
		{"export job of the task", board.Actor{Role: api.RoleDeveloper, Purpose: api.PurposeExport, Ticket: taskN, Name: "Eve", Session: "s-exp"}, []string{"mem-global", "mem-first", "mem-both"}},
		{"developer of a task without a project", board.Actor{Role: api.RoleDeveloper, Ticket: int64(noProject.Number), Name: "Dan", Session: "s-dev2"}, []string{"mem-global"}},
	}
	for _, c := range cases {
		p, err := h.e.rolePrompt(h.ctx, c.a)
		if err != nil {
			t.Fatalf("%s: %v", c.who, err)
		}
		if !strings.Contains(p, "omo ai memory save") || !strings.Contains(p, "omo ai memory show ID") {
			t.Errorf("%s: prompt does not teach the memory commands:\n%s", c.who, p)
		}
		h.wantMemories(c.who, p, ids, c.want...)
	}
}

func TestMemoryOmoPromptSaysSoWhenThereAreNoMemories(t *testing.T) {
	h := newHarness(t)
	h.setMemoryMode(api.MemoryModeOmo)
	p, err := h.e.rolePrompt(h.ctx, board.Actor{Role: api.RoleCEO, Name: "Cleo", Session: "s-ceo"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p, "no memories") {
		t.Errorf("an empty store is not said plainly:\n%s", p)
	}
}

func TestMemoryOffPromptForEveryRole(t *testing.T) {
	h := newHarness(t)
	h.setMemoryMode(api.MemoryModeOff)
	task := h.standalone("Task")
	story := h.story("Story")
	for who, a := range map[string]board.Actor{
		"ceo":       {Role: api.RoleCEO, Name: "Cleo", Session: "s-ceo"},
		"pm":        {Role: api.RolePM, Ticket: story, Name: "Pat", Session: "s-pm"},
		"developer": {Role: api.RoleDeveloper, Ticket: task, Name: "Dan", Session: "s-dev"},
		"reviewer":  {Role: api.RoleReviewer, Ticket: task, Name: "Rita", Session: "s-rev", ReviewRound: 1},
		"export":    {Role: api.RoleDeveloper, Purpose: api.PurposeExport, Ticket: task, Name: "Eve", Session: "s-exp"},
	} {
		p, err := h.e.rolePrompt(h.ctx, a)
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		if !strings.Contains(p, "AGENTS.md") || !strings.Contains(p, "already exists") {
			t.Errorf("%s: prompt lacks the memory-off rules:\n%s", who, p)
		}
		if strings.Contains(p, "omo ai memory save") {
			t.Errorf("%s: prompt teaches the omo store in mode off", who)
		}
	}
}

func TestMemoryProviderModeAddsNothing(t *testing.T) {
	h := newHarness(t)
	task := h.standalone("Task")
	a := board.Actor{Role: api.RoleDeveloper, Ticket: task, Name: "Dan", Session: "s-dev"}
	if err := h.st.PutPromptIf("", "developer-instructions", "Always write tests first."); err != nil {
		t.Fatal(err)
	}
	provider, err := h.e.rolePrompt(h.ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"memory-omo", "memory-off"} {
		if err := h.st.PutPromptIf("", name, "MEMORY-BLOCK-"+name); err != nil {
			t.Fatal(err)
		}
	}
	provider2, err := h.e.rolePrompt(h.ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if provider != provider2 || strings.Contains(provider, "MEMORY-BLOCK") || strings.Contains(strings.ToLower(provider), "memory") {
		t.Errorf("mode provider changed the prompt:\n%s", provider2)
	}
	// The block is joined to the instructions: instructions + blank line + block.
	h.setMemoryMode(api.MemoryModeOff)
	off, err := h.e.rolePrompt(h.ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	h.setMemoryMode(api.MemoryModeProvider)
	if err := h.st.PutPromptIf("", "developer-instructions", "Always write tests first.\n\nMEMORY-BLOCK-memory-off"); err != nil {
		t.Fatal(err)
	}
	joined, err := h.e.rolePrompt(h.ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if off != joined {
		t.Errorf("the block is not joined to the instructions like a skill set:\noff:\n%s\njoined:\n%s", off, joined)
	}
}

func TestCustomizedRolePromptStillGetsTheMemoryBlock(t *testing.T) {
	h := newHarness(t)
	h.setMemoryMode(api.MemoryModeOff)
	task := h.standalone("Task")
	if err := h.st.PutPromptIf("", "developer", "Custom.\n{{.Instructions}}"); err != nil {
		t.Fatal(err)
	}
	p, err := h.e.rolePrompt(h.ctx, board.Actor{Role: api.RoleDeveloper, Ticket: task, Name: "Dan", Session: "s-dev"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p, "Custom.\n") || !strings.Contains(p, "AGENTS.md") {
		t.Errorf("a customized role prompt lacks the memory block:\n%s", p)
	}
}

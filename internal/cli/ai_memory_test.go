package cli

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
)

var memoryID = regexp.MustCompile(`memory saved: ([0-9a-f]{12})`)

func (e *aiEnv) setMemory(patch map[string]any) {
	e.t.Helper()
	if err := e.user.Do(context.Background(), http.MethodPatch, "/api/settings", map[string]any{"memory": patch}, nil); err != nil {
		e.t.Fatal(err)
	}
}

// The memory verbs: refused while the mode is not omo, then save (words,
// file, standard input), show, list with filters, remove and the limits.
func TestAIMemoryVerbs(t *testing.T) {
	e := startAI(t)
	out, err := e.run("", "memory", "list")
	if err == nil || !strings.Contains(err.Error(), "memory module is not set to omo") {
		t.Fatalf("list in mode provider: %v %q", err, out)
	}
	if _, err := e.run("", "memory", "save", "--global", "--title", "t", "body"); err == nil || !strings.Contains(err.Error(), "not set to omo") {
		t.Fatalf("save in mode provider: %v", err)
	}
	e.setMemory(map[string]any{"mode": "omo", "max_global": 1, "max_per_project": 1})

	// Checks that come before any text is read.
	if _, err := e.run("", "memory", "save", "--title", "t", "body"); err == nil || !strings.Contains(err.Error(), "--global, or --project") {
		t.Fatalf("no scope: %v", err)
	}
	if _, err := e.run("", "memory", "save", "--global", "--project", e.project, "--title", "t", "body"); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("both scopes: %v", err)
	}
	if _, err := e.run("", "memory", "list", "--global", "--project", e.project); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("both filters: %v", err)
	}

	out = e.must("", "memory", "save", "--project", e.project, "--title", "Tests need Postgres", "Start it with make db.")
	m := memoryID.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no id printed: %q", out)
	}
	id := m[1]
	contains(t, out, "Tests need Postgres  (projects "+e.project+")")

	// The body from standard input and from a file; global scope.
	out = e.must("line one\nline two\n", "memory", "save", "--global", "--title", "Conventions", "--body-file", "-")
	global := memoryID.FindStringSubmatch(out)[1]
	file := t.TempDir() + "/body.md"
	if err := os.WriteFile(file, []byte("from a file"), 0o600); err != nil {
		t.Fatal(err)
	}

	show := e.must("", "memory", "show", global)
	contains(t, show, "memory "+global+": Conventions\nscope: global\nsaved by: user, ")
	contains(t, show, "\n    line one\n    line two\n")
	contains(t, e.must("", "memory", "show", id), "scope: projects "+e.project)

	list := e.must("", "memory", "list")
	contains(t, list, id+"  Tests need Postgres  (projects "+e.project+")")
	contains(t, list, global+"  Conventions  (global)")
	if got := e.must("", "memory", "list", "--global"); !strings.Contains(got, global) || strings.Contains(got, id) {
		t.Fatalf("--global lists %q", got)
	}
	if got := e.must("", "memory", "list", "--project", e.project); !strings.Contains(got, id) || strings.Contains(got, global) {
		t.Fatalf("--project lists %q", got)
	}
	json := e.must("", "--json", "memory", "list")
	contains(t, json, `"memories"`)

	// The limits, with the instruction to remove one first.
	_, err = e.run("", "memory", "save", "--global", "--title", "again", "--body-file", file)
	if err == nil || !strings.Contains(err.Error(), "limit of 1 global memories is reached") || !strings.Contains(err.Error(), "remove a memory that is no longer needed first") {
		t.Fatalf("global limit: %v", err)
	}
	_, err = e.run("", "memory", "save", "--project", e.project, "--title", "again", "text")
	if err == nil || !strings.Contains(err.Error(), "is reached") {
		t.Fatalf("project limit: %v", err)
	}
	contains(t, e.must("", "memory", "remove", global), "memory "+global+" removed")
	if _, err := e.run("", "memory", "show", global); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("show after remove: %v", err)
	}
	contains(t, e.must("", "memory", "save", "--global", "--title", "again", "--body-file", file), "memory saved: ")

	// An agent saves as itself.
	sess, err := e.board.CreateSession(context.Background(), board.NewSession{Role: api.RoleCEO, Name: "ceo-sam"})
	if err != nil {
		t.Fatal(err)
	}
	e.must("", "memory", "remove", id)
	t.Setenv("OMO_AGENT_ID", sess.ID)
	out = e.must("", "memory", "save", "--project", e.project, "--title", "By the ceo", "text")
	by := memoryID.FindStringSubmatch(out)[1]
	contains(t, e.must("", "memory", "show", by), "saved by: ceo ceo-sam, ")
}

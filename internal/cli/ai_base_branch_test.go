package cli

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
)

func TestAITicketBaseBranch(t *testing.T) {
	e := startAI(t)
	ctx := context.Background()
	projects, err := e.user.Projects(ctx, "", false)
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects = %+v, error = %v", projects, err)
	}
	repo := projects[0].Path
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("commit", "--allow-empty", "-m", "initial")
	original := git("branch", "--show-current")
	git("branch", "release/v2")
	git("tag", "a-tag")
	sess, err := e.board.CreateSession(ctx, board.NewSession{Role: api.RoleCEO, Name: "ceo-sam"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMO_AGENT_ID", sess.ID)
	e.story("Work")
	contains(t, e.must("", "ticket", "update", "1", "--base-branch", e.project+"=release/v2"), "#1 story planning Work")
	contains(t, e.must("", "ticket", "show", "1"), "base branch ("+e.project+"): release/v2\n")
	if got := git("branch", "--show-current"); got != original {
		t.Fatalf("project checkout changed: %q, want %q", got, original)
	}
	for _, branch := range []string{"missing", "a-tag", original + "~1"} {
		if _, err := e.run("", "ticket", "update", "1", "--base-branch", e.project+"="+branch); err == nil || !strings.Contains(err.Error(), "("+api.CodeValidation+")") {
			t.Fatalf("invalid branch %q: %v", branch, err)
		}
	}
	if _, err := e.run("", "ticket", "update", "1", "--base-branch", "missing=release/v2"); err == nil || !strings.Contains(err.Error(), "not a project") {
		t.Fatalf("unknown project: %v", err)
	}
	contains(t, e.must("", "ticket", "show", "1"), "base branch ("+e.project+"): release/v2\n")

	// Ready without work retains the board's existing edit rules.
	asUser(t)
	e.must("", "ticket", "move", "1", "ready")
	t.Setenv("OMO_AGENT_ID", sess.ID)
	e.must("", "ticket", "update", "1", "--base-branch", e.project+"="+original)
	if err := e.board.ClaimStart(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := e.run("", "ticket", "update", "1", "--base-branch", e.project+"=release/v2"); err == nil || !strings.Contains(err.Error(), "("+api.CodeConflict+")") {
		t.Fatalf("claimed ticket: %v", err)
	}
	if err := e.board.ReleaseClaim(ctx, 1); err != nil {
		t.Fatal(err)
	}
	asUser(t)
	e.must("", "ticket", "move", "1", "planning")
	t.Setenv("OMO_AGENT_ID", sess.ID)
	if err := e.board.SetBranch(ctx, 1, e.project, "omo/work", "/unused-worktree"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.run("", "ticket", "update", "1", "--base-branch", e.project+"=release/v2"); err == nil || !strings.Contains(err.Error(), "(field_locked)") {
		t.Fatalf("started ticket: %v", err)
	}
	contains(t, e.must("", "ticket", "show", "1"), "base branch ("+e.project+"): "+original+"\n")
}

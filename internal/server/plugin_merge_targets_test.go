package server

import (
	"context"
	"testing"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
	"github.com/scolastico-dev/one-man-office/internal/plugins"
)

func movedEvent(ticket map[string]any, to api.Column, action string) plugins.Event {
	return plugins.Event{Name: plugins.EventTicketMoved, At: time.Now(), Data: map[string]any{
		"ticket": ticket, "from": string(api.ColumnReview), "to": string(to), "action": action,
	}}
}

func TestMergeTargetsOnLocalMergeOnly(t *testing.T) {
	isolateGit(t)
	s := newTestServer(t)
	ctx := context.Background()
	p, err := s.settings.AddProject(committedRepo(t, "main"), "app")
	if err != nil {
		t.Fatal(err)
	}
	tk, err := s.board.Create(ctx, board.User, api.CreateTicket{Type: api.TypeTask, Title: "t", Projects: []string{p.ID}})
	if err != nil {
		t.Fatal(err)
	}
	payload := func(resolution api.Resolution) map[string]any {
		cur := tk.TicketSummary
		cur.Resolution = resolution
		return plugins.TicketPayload(cur, "")
	}
	if payload(api.ResolutionExported)["resolution"] != "exported" {
		t.Fatalf("the ticket payload has no resolution")
	}

	merged := movedEvent(payload(api.ResolutionCompleted), api.ColumnDone, board.ActionMerged)
	s.addMergeTargets(ctx, &merged)
	targets, ok := merged.Data["merge_targets"].([]any)
	if !ok || len(targets) != 1 {
		t.Fatalf("merge_targets of a local merge: %#v", merged.Data["merge_targets"])
	}
	target := targets[0].(map[string]any)
	folder := target["folder"].(map[string]any)
	if target["project"] != p.ID || target["branch"] != "main" || folder["kind"] != "repository" || folder["path"] != pluginRealPath(t, p.Path) || folder["available"] != true {
		t.Fatalf("target: %#v", target)
	}

	exported := movedEvent(payload(api.ResolutionExported), api.ColumnDone, board.ActionMerged)
	s.addMergeTargets(ctx, &exported)
	if got := exported.Data["merge_targets"]; len(got.([]any)) != 0 {
		t.Fatalf("an exported ticket got merge targets: %#v", got)
	}

	other := movedEvent(payload(api.ResolutionCompleted), api.ColumnReview, board.ActionHandIn)
	s.addMergeTargets(ctx, &other)
	if _, has := other.Data["merge_targets"]; has {
		t.Fatalf("a move that is no merge got merge targets")
	}
}

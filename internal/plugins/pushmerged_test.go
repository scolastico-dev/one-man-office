package plugins

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// These tests run plugins/push-merged with real temporary git repositories
// (see pbRepos): the project folder is one commit ahead of its remote, as it
// is right after omo merged a ticket into it.

type pmCase struct {
	resolution string
	action     string
	to         string
	story      any
}

func pmEvent(r *pbRepos, c pmCase) Event {
	if c.resolution == "" {
		c.resolution = "completed"
	}
	if c.action == "" {
		c.action = "merged"
	}
	if c.to == "" {
		c.to = "done"
	}
	folder := map[string]any{"project": "app", "kind": "repository", "path": r.project, "available": true, "reason": ""}
	return Event{Name: EventTicketMoved, At: time.Now(), Data: map[string]any{
		"ticket":        map[string]any{"number": 7, "type": "task", "title": "t", "column": c.to, "resolution": c.resolution, "story": c.story},
		"from":          "review",
		"to":            c.to,
		"action":        c.action,
		"merge_targets": []any{map[string]any{"project": "app", "branch": "main", "folder": folder}},
	}}
}

// pmPushed runs the plugin with config over the defaults on one event and
// reports whether the remote's main moved to the project's main.
func pmPushed(t *testing.T, config map[string]any, c pmCase) bool {
	t.Helper()
	r := newPbRepos(t)
	r.commit(r.project, "merged.txt", "merged\n", "merged work")
	e := newEnv(t)
	m := e.shippedPlugin("push-merged")
	merged := map[string]any{}
	for k, v := range m.DefaultConfig {
		merged[k] = v
	}
	for k, v := range config {
		merged[k] = v
	}
	if errs := e.load(enabled("push-merged", merged)); errs["push-merged"] != nil {
		t.Fatal(errs["push-merged"])
	}
	before := pbGit(t, r.remote, "rev-parse", "main")
	e.m.Dispatch(pmEvent(r, c))
	e.waitFinished("push-merged", 1)
	after := pbGit(t, r.remote, "rev-parse", "main")
	if after != before && after != r.head() {
		t.Fatalf("the remote is at %s, want %s or %s", after, before, r.head())
	}
	return after == r.head()
}

func TestPushMergedManifest(t *testing.T) {
	e := newEnv(t)
	m := e.shippedPlugin("push-merged")
	if m.Name != "push-merged" || m.Version == "" || m.Description == "" {
		t.Fatalf("manifest %q %q %q", m.Name, m.Version, m.Description)
	}
	if m.DefaultConfig["push_tickets"] != true || m.DefaultConfig["push_story_tasks"] != false {
		t.Fatalf("defaults %v", m.DefaultConfig)
	}
	keys := map[string]bool{}
	for _, f := range m.ConfigFields {
		keys[f.Key] = true
	}
	for _, k := range []string{"push_tickets", "push_story_tasks", "push_timeout_seconds"} {
		if !keys[k] {
			t.Errorf("config field %s is missing", k)
		}
	}
	var events []string
	for _, h := range m.Hooks {
		events = append(events, h.Event)
	}
	if !slices.Equal(events, []string{EventTicketMoved}) {
		t.Fatalf("hooks %v", events)
	}
}

func TestPushMergedDefaultsPushATicketAndNotATicketOfAStory(t *testing.T) {
	if !pmPushed(t, nil, pmCase{}) {
		t.Fatal("the merge of a ticket was not pushed")
	}
	if pmPushed(t, nil, pmCase{story: 3}) {
		t.Fatal("the merge of a ticket of a story was pushed")
	}
}

func TestPushMergedStoryTasksSetting(t *testing.T) {
	if !pmPushed(t, map[string]any{"push_story_tasks": true}, pmCase{story: 3}) {
		t.Fatal("the merge of a ticket of a story was not pushed with the setting on")
	}
	if pmPushed(t, map[string]any{"push_story_tasks": true, "push_tickets": false}, pmCase{}) {
		t.Fatal("a ticket was pushed with push_tickets off")
	}
}

func TestPushMergedTicketSettingOff(t *testing.T) {
	if pmPushed(t, map[string]any{"push_tickets": false}, pmCase{}) {
		t.Fatal("the merge of a ticket was pushed with the setting off")
	}
}

func TestPushMergedNeverPushesAnExportedTicketOrAnotherMove(t *testing.T) {
	both := map[string]any{"push_tickets": true, "push_story_tasks": true}
	for name, c := range map[string]pmCase{
		"exported":      {resolution: "exported"},
		"exported task": {resolution: "exported", story: 3},
		"cancelled":     {resolution: "cancelled"},
		"hand in":       {action: "hand_in", to: "review"},
	} {
		if pmPushed(t, both, c) {
			t.Errorf("%s: pushed", name)
		}
	}
}

func TestPushMergedLogsWhatItDid(t *testing.T) {
	r := newPbRepos(t)
	r.commit(r.project, "merged.txt", "merged\n", "merged work")
	e := newEnv(t)
	m := e.shippedPlugin("push-merged")
	e.load(enabled("push-merged", map[string]any(m.DefaultConfig)))
	e.m.Dispatch(pmEvent(r, pmCase{}))
	e.waitFinished("push-merged", 1)
	if log := e.logText("push-merged"); !strings.Contains(log, "pushed `main` of app to origin") {
		t.Fatalf("log %q", log)
	}
}

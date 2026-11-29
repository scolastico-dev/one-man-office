package server

import (
	"context"
	"net/http"
	"slices"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
	"github.com/scolastico-dev/one-man-office/internal/plugins"
)

// Folder context follows the same trusted records and gitfile checks as shells.
// Unavailable paths are never exposed as usable launch destinations.
func (s *Server) pluginFolder(ctx context.Context, ticket int, project string) map[string]any {
	out := map[string]any{"project": project, "kind": "repository", "path": "", "available": false, "reason": ""}
	req := api.OpenTerminalRequest{Project: project}
	if ticket > 0 {
		req.Ticket = &ticket
		out["kind"] = "worktree"
		if project == "" {
			out["kind"] = "working_directory"
		}
	}
	if project != "" {
		p, ok := s.settings.Project(project)
		if !ok || !p.Enabled {
			out["reason"] = "project_unavailable"
			return out
		}
	}
	spec, err := s.shellSpec((&http.Request{}).WithContext(ctx), req)
	// An empty selection means a projectless directory here, not the shell's
	// convenient inference of a newly associated single project.
	if err != nil || spec.Project != project {
		out["reason"] = "folder_unavailable"
		return out
	}
	out["path"], out["available"] = spec.Dir, true
	return out
}

func (s *Server) pluginTicketPayload(ctx context.Context, t api.TicketSummary) map[string]any {
	out := plugins.TicketPayload(t, s.Address())
	folders := make([]any, 0, len(t.Projects))
	for _, p := range t.Projects {
		folders = append(folders, s.pluginFolder(ctx, t.Number, p.Project))
	}
	if len(t.Projects) == 0 && t.Type == api.TypeTask {
		folders = append(folders, s.pluginFolder(ctx, t.Number, ""))
	}
	out["folders"] = folders
	return out
}

func (s *Server) pluginProjectContext(ctx context.Context, ticket int, id string, projects []api.TicketProject) (map[string]any, error) {
	if p, ok := s.settings.Project(id); !ok || !p.Enabled {
		return nil, api.Errorf(api.CodeNotFound, "enabled project does not exist")
	}
	if ticket > 0 && !slices.ContainsFunc(projects, func(p api.TicketProject) bool { return p.Project == id }) {
		err := api.Errorf(api.CodeValidation, "project must belong to the selected ticket")
		err.Details = api.FieldDetail{Field: "project"}
		return nil, err
	}
	out := s.pluginFolder(ctx, ticket, id)
	if out["available"] != true {
		return nil, api.Errorf(api.CodeConflict, "the selected project folder is unavailable")
	}
	delete(out, "project")
	out["id"] = id
	return out, nil
}

// addMergeTargets adds the key "merge_targets" to a ticket_moved event that
// ends a ticket as completed by its merge into its target branch: one entry
// {project, branch, folder} per project with the branch the work went into
// (the base branch, or the story's branch for a task of a story) and the
// project's own repository folder (the same entry as a gate's `folder`). Any
// other event stays as it is. A ticket that cannot be read any more gets an
// empty list.
func (s *Server) addMergeTargets(ctx context.Context, e *plugins.Event) {
	if e.Name != plugins.EventTicketMoved || e.Data["to"] != string(api.ColumnDone) || e.Data["action"] != board.ActionMerged {
		return
	}
	targets := []any{}
	defer func() { e.Data["merge_targets"] = targets }()
	t, ok := e.Data["ticket"].(map[string]any)
	if !ok || t["resolution"] != string(api.ResolutionCompleted) {
		return
	}
	n, ok := t["number"].(int)
	if !ok {
		return
	}
	tk, err := s.board.Get(ctx, board.User, int64(n))
	if err != nil {
		return
	}
	var story *api.Ticket
	if tk.Story != nil {
		if st, err := s.board.Get(ctx, board.User, int64(*tk.Story)); err == nil {
			story = &st
		}
	}
	for _, p := range tk.Projects {
		branch := p.BaseBranch
		if tk.Story != nil {
			branch = ""
			if story != nil {
				for _, sp := range story.Projects {
					if sp.Project == p.Project {
						branch = sp.Branch
					}
				}
			}
		}
		if branch == "" {
			continue
		}
		targets = append(targets, map[string]any{"project": p.Project, "branch": branch, "folder": s.pluginFolder(ctx, 0, p.Project)})
	}
}

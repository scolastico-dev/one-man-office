package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/aicmd"
	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/apiclient"
	"github.com/scolastico-dev/one-man-office/internal/settings"
)

func runMaintenance(t *testing.T, s *Server, session, tool string, input any) aicmd.Result {
	t.Helper()
	for _, command := range aicmd.Commands() {
		if command.Tool != tool {
			continue
		}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		in := reflect.New(command.Input).Interface()
		if err := json.Unmarshal(raw, in); err != nil {
			t.Fatal(err)
		}
		client := apiclient.NewWithTransport(apiclient.HandlerTransport(s.SocketHandler()), session)
		result, err := command.Run(context.Background(), client, in)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	t.Fatalf("missing maintenance command %s", tool)
	return aicmd.Result{}
}

func TestMaintenanceAccess(t *testing.T) {
	s := newTestServer(t)
	routes := []string{"/api/maintenance/repository", "/api/maintenance/project", "/api/maintenance/reload", "/api/maintenance/rescan"}
	for _, role := range []api.Role{api.RoleUser, api.RoleCEO, api.RolePM, api.RoleDeveloper, api.RoleReviewer} {
		session := ""
		if role != api.RoleUser {
			session = liveSession(t, s, role).ID
		}
		for _, route := range routes {
			rec := socketDo(t, s, "POST", route, map[string]any{}, session)
			allowed := role == api.RoleUser || role == api.RoleCEO
			if !allowed {
				wantStatus(t, rec.Code, http.StatusForbidden)
			} else if strings.HasSuffix(route, "/reload") || strings.HasSuffix(route, "/rescan") {
				wantStatus(t, rec.Code, http.StatusOK)
			} else {
				wantStatus(t, rec.Code, http.StatusUnprocessableEntity)
			}
		}
	}
}

func TestMaintenanceCommands(t *testing.T) {
	s := newTestServer(t)
	ceo := liveSession(t, s, api.RoleCEO).ID
	path := filepath.Join(t.TempDir(), "new-repo")
	result := runMaintenance(t, s, ceo, "project_create", map[string]any{"path": path, "name": "New project"})
	var created api.Project
	if err := json.Unmarshal(result.Value, &created); err != nil {
		t.Fatal(err)
	}
	if created.Path != path || created.Name != "New project" || !created.Enabled || created.Missing {
		t.Fatalf("project: %+v", created)
	}
	if _, err := os.Stat(filepath.Join(path, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Text, created.ID) {
		t.Fatalf("output: %s", result.Text)
	}
	// Existing destinations are never reinitialized, and registration stays intact.
	rec := socketDo(t, s, "POST", "/api/maintenance/repository", map[string]any{"path": path}, ceo)
	wantStatus(t, rec.Code, http.StatusConflict)
	if len(s.settings.Projects(true)) != 1 {
		t.Fatal("duplicate registration")
	}
	existing := newRepo(t)
	result = runMaintenance(t, s, ceo, "project_add", map[string]any{"path": existing})
	var added api.Project
	if err := json.Unmarshal(result.Value, &added); err != nil {
		t.Fatal(err)
	}
	if added.Path != existing || added.Missing {
		t.Fatalf("added: %+v", added)
	}
	// Reload is synchronous, uses last-valid semantics, and reports broken files.
	config := filepath.Join(s.opts.Layout.Root, "settings.yaml")
	if err := os.WriteFile(config, []byte("limits:\n  tasks: 7\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runMaintenance(t, s, ceo, "config_reload", map[string]any{})
	if s.settings.General().Limits.Tasks != 7 {
		t.Fatal("reload did not apply settings")
	}
	if err := os.WriteFile(config, []byte("limits: [broken"), 0600); err != nil {
		t.Fatal(err)
	}
	result = runMaintenance(t, s, ceo, "config_reload", map[string]any{})
	if !strings.Contains(string(result.Value), "settings.yaml") || !strings.Contains(result.Text, "ignored") || s.settings.General().Limits.Tasks != 7 {
		t.Fatalf("invalid reload: %s", result.Text)
	}
	// Rescan returns only after discovery has registered the new repository.
	root := t.TempDir()
	found := filepath.Join(root, "discovered")
	if err := os.Rename(newRepo(t), found); err != nil {
		t.Fatal(err)
	}
	general := s.settings.General()
	general.WorkspaceRoots = []settings.WorkspaceRoot{{Path: root, MaxDepth: 4}}
	if err := s.settings.SetGeneralIf("", general); err != nil {
		t.Fatal(err)
	}
	result = runMaintenance(t, s, ceo, "project_rescan", map[string]any{})
	var report api.ScanReport
	if err := json.Unmarshal(result.Value, &report); err != nil {
		t.Fatal(err)
	}
	if report.FinishedAt.IsZero() || len(report.Roots) != 1 || len(s.settings.SearchProjects("discovered")) != 1 {
		t.Fatalf("rescan: %+v", report)
	}
}

func TestMaintenanceToolsCEOOnly(t *testing.T) {
	s := newTestServer(t)
	for _, role := range []api.Role{api.RoleCEO, api.RoleDeveloper, api.RoleReviewer, api.RolePM} {
		names := listToolNames(t, viaSocket(t, s, liveSession(t, s, role).ID))
		for _, tool := range []string{"project_create", "project_add", "config_reload", "project_rescan"} {
			if slices.Contains(names, tool) != (role == api.RoleCEO) {
				t.Errorf("%s visibility for %s: %v", tool, role, names)
			}
		}
	}
}

func TestMaintenanceRepositoryPaths(t *testing.T) {
	s := newTestServer(t)
	ceo := liveSession(t, s, api.RoleCEO).ID
	root := t.TempDir()
	existing := filepath.Join(root, "existing")
	if err := os.WriteFile(existing, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(newRepo(t), "nested")
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"relative", http.StatusUnprocessableEntity},
		{filepath.Join(root, "missing", "repo"), http.StatusUnprocessableEntity},
		{filepath.Join(s.opts.Layout.Root, "repository"), http.StatusUnprocessableEntity},
		{nested, http.StatusUnprocessableEntity},
		{existing, http.StatusConflict},
	} {
		rec := socketDo(t, s, "POST", "/api/maintenance/repository", api.CreateProject{Path: tc.path}, ceo)
		wantStatus(t, rec.Code, tc.status)
	}
	data, err := os.ReadFile(existing)
	if err != nil || string(data) != "keep" {
		t.Fatalf("existing file changed: %q, %v", data, err)
	}
	if _, err := os.Stat(nested); !os.IsNotExist(err) {
		t.Fatalf("nested destination created: %v", err)
	}
	// A registration failure reports the completed initialization and keeps it.
	partial := filepath.Join(root, "partial")
	rec := socketDo(t, s, "POST", "/api/maintenance/repository", api.CreateProject{Path: partial, Name: "bad\nname"}, ceo)
	wantStatus(t, rec.Code, http.StatusUnprocessableEntity)
	if !strings.Contains(rec.Body.String(), "registration failed") {
		t.Fatalf("missing recovery information: %s", rec.Body)
	}
	if _, err := os.Stat(filepath.Join(partial, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	if len(s.settings.Projects(true)) != 0 {
		t.Fatal("failed creation registered a project")
	}
}

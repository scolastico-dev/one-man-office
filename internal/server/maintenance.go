package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/settings"
)

func (s *Server) registerMaintenance(mux *http.ServeMux) {
	s.registerRoutes(mux, []apiRoute{
		{"POST /api/maintenance/repository", s.createRepository, ceoMaintenance},
		{"POST /api/maintenance/project", s.createProject, ceoMaintenance},
		{"POST /api/maintenance/reload", s.reloadSettings, ceoMaintenance},
		{"POST /api/maintenance/rescan", s.postRescan, ceoMaintenance},
	})
}

func (s *Server) createRepository(w http.ResponseWriter, r *http.Request) {
	var req api.CreateProject
	if err := decodeSettings(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	path := filepath.Clean(settings.ExpandPath(strings.TrimSpace(req.Path)))
	if !filepath.IsAbs(path) {
		writeError(w, r, api.Errorf(api.CodeValidation, "path must be absolute"))
		return
	}
	// Resolve the existing parent before checking omo's reserved folders.
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		writeError(w, r, api.Errorf(api.CodeValidation, "the parent folder must exist: %v", err))
		return
	}
	path = filepath.Join(parent, filepath.Base(path))
	home, err := filepath.EvalSymlinks(s.opts.Layout.Root)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if path == home || inside(home, path) {
		writeError(w, r, api.Errorf(api.CodeValidation, "a project must be outside omo's home folder"))
		return
	}
	if err := s.git.InitRepository(r.Context(), path); err != nil {
		code := api.CodeValidation
		if errors.Is(err, os.ErrExist) {
			code = api.CodeConflict
		}
		writeError(w, r, api.Errorf(code, "could not create repository at %s: %v; any created files were kept", path, err))
		return
	}
	p, err := s.settings.AddProject(path, req.Name)
	if err != nil {
		writeError(w, r, api.Errorf(api.CodeValidation, "repository created at %s, but registration failed: %v; register it with omo ai project add", path, err))
		return
	}
	s.waitSettingsEvents(r.Context())
	writeJSON(w, http.StatusCreated, s.withBranches(r.Context(), []settings.Project{p})[0])
}

func (s *Server) reloadSettings(w http.ResponseWriter, r *http.Request) {
	var req struct{}
	if err := decodeSettings(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	s.settings.Reload()
	s.waitSettingsEvents(r.Context())
	writeJSON(w, http.StatusOK, api.SettingsReload{Errors: s.settings.Errors()})
}

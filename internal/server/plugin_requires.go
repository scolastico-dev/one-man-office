package server

import (
	"context"
	"path/filepath"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/db"
	"github.com/scolastico-dev/one-man-office/internal/pluginmanager"
	"github.com/scolastico-dev/one-man-office/internal/plugins"
	"github.com/scolastico-dev/one-man-office/internal/settings"
)

// maxRequireDepth bounds how deep plugins that require plugins are followed
// when installing.
const maxRequireDepth = 8

// installPluginTreeAck is installPluginTree for a plugin whose requirements
// must be met: before the new tree replaces the installed one, the plugins
// it requires are made present (see requireRun). A refusal leaves the
// installed tree as it was, and removes the plugins this call installed.
func (s *Server) installPluginTreeAck(ctx context.Context, p api.PluginSettings, ack string) (api.PluginSettings, error) {
	r := &requireRun{s: s, ack: ack, seen: map[string]bool{p.Name: true}}
	out, _, err := pluginmanager.InstallWith(ctx, s.plugins.o, p, func(man plugins.Manifest) error {
		return r.ensure(ctx, man.Requires, 0)
	})
	if err != nil {
		r.rollback(ctx)
		return p, pluginInstallError(ctx, err)
	}
	return out, nil
}

// requireRun is one install's work on the plugins the installed plugin
// requires. A required plugin that has settings is left as it is (a
// disabled one keeps the plugin that needs it from running, and says so),
// but the plugins it requires are checked in turn; any other is installed
// from omo's plugin list, with the acknowledgement ack covering its tag like
// an install of its own, and so are the plugins it requires (at most eight
// levels). A plugin the list does not name makes the install fail: omo
// cannot know where to fetch it from. When it fails, the plugins installed
// on the way are removed again.
type requireRun struct {
	s         *Server
	ack       string
	seen      map[string]bool
	installed []string
}

func (r *requireRun) ensure(ctx context.Context, needs []string, depth int) error {
	for _, need := range needs {
		if r.seen[need] {
			continue
		}
		r.seen[need] = true
		if r.s.settings.Revision(settings.SectionPlugins, need) != api.NoRevision {
			man, err := plugins.ReadManifest(filepath.Join(r.s.plugins.o.Root, need))
			if err != nil {
				continue // the plugin shows its own state
			}
			if depth >= maxRequireDepth {
				return requireError(need, "the chain of required plugins is too long")
			}
			if err := r.ensure(ctx, man.Requires, depth+1); err != nil {
				return err
			}
			continue
		}
		if depth >= maxRequireDepth {
			return requireError(need, "the chain of required plugins is too long")
		}
		if err := r.install(ctx, need, depth); err != nil {
			return err
		}
	}
	return nil
}

// install installs the plugin need from omo's plugin list. Its own
// requirements are made present before its tree is activated.
func (r *requireRun) install(ctx context.Context, need string, depth int) error {
	s := r.s
	cat, _, err := s.readCatalog(ctx, false)
	if err != nil {
		return requireError(need, "omo's plugin list cannot be read to install it")
	}
	var listed *api.CatalogPlugin
	for i := range cat.Plugins {
		if cat.Plugins[i].Name == need {
			listed = &cat.Plugins[i]
		}
	}
	if listed == nil {
		return requireError(need, "it is not installed and omo's plugin list does not name it; install it first")
	}
	release, err := s.claimPlugin(need)
	if err != nil {
		return err
	}
	defer release()
	want := api.PluginSettings{Name: need, Source: listed.Source, Subpath: listed.Subpath, Ref: listed.Ref, Enabled: true, Config: map[string]any{}}
	if err := s.checkPluginSource(ctx, want, r.ack); err != nil {
		return err
	}
	out, _, err := pluginmanager.InstallWith(ctx, s.plugins.o, want, func(man plugins.Manifest) error {
		return r.ensure(ctx, man.Requires, depth+1)
	})
	if err != nil {
		return pluginInstallError(ctx, err)
	}
	if err := s.settings.PutPluginIf(api.NoRevision, out); err != nil {
		if rmErr := pluginmanager.Remove(s.plugins.o, need); rmErr != nil {
			s.log.Printf("plugins: remove %s after its settings were refused: %v", need, rmErr)
		}
		return err
	}
	r.installed = append(r.installed, need)
	s.waitSettingsEvents(ctx)
	s.log.Printf("plugins: installed %s, which another plugin requires", need)
	return nil
}

// rollback removes the plugins this run installed, latest first: settings
// first, then the runtime without them, then the tree and the stored values.
func (r *requireRun) rollback(ctx context.Context) {
	s := r.s
	for i := len(r.installed) - 1; i >= 0; i-- {
		name := r.installed[i]
		if err := s.settings.DeletePluginIf("", name); err != nil {
			s.log.Printf("plugins: remove %s again after a failed install: %v", name, err)
			continue
		}
		s.waitSettingsEvents(ctx)
		f := &s.plugins
		f.mu.Lock()
		s.loadPluginsLocked(true, name)
		if err := pluginmanager.Remove(f.o, name); err != nil {
			s.log.Printf("plugins: remove the tree of %s after a failed install: %v", name, err)
		}
		if err := db.DeletePluginData(s.db, name); err != nil {
			s.log.Printf("plugins: delete the stored values of %s: %v", name, err)
		}
		f.mu.Unlock()
		s.reloadPlugins(true)
	}
	r.installed = nil
}

// requireError is the refusal of an install whose required plugin cannot be
// provided.
func requireError(need, why string) error {
	e := api.Errorf(api.CodeValidation, "the plugin requires the plugin %s, and %s", pluginMessage(need), why)
	e.Details = api.FieldDetail{Field: "requires"}
	return e
}

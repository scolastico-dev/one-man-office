package server

import (
	"context"
	"path/filepath"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/pluginmanager"
	"github.com/scolastico-dev/one-man-office/internal/plugins"
	"github.com/scolastico-dev/one-man-office/internal/settings"
)

// maxRequireDepth bounds how deep plugins that require plugins are followed
// when installing.
const maxRequireDepth = 8

// ensureRequired makes sure every plugin the installed tree of name requires
// is present: a plugin that has settings is left as it is (a disabled one
// keeps the plugin that needs it from running, and says so), any other is
// installed from omo's plugin list, with the acknowledgement ack covering
// its tag like an install of its own, and so are the plugins it requires. A
// plugin the list does not name makes the install fail: omo cannot know
// where to fetch it from. Plugins installed here stay when a later step
// fails.
func (s *Server) ensureRequired(ctx context.Context, name, ack string) error {
	return s.ensureRequiredAt(ctx, name, ack, 0, map[string]bool{name: true})
}

func (s *Server) ensureRequiredAt(ctx context.Context, name, ack string, depth int, seen map[string]bool) error {
	man, err := plugins.ReadManifest(filepath.Join(s.plugins.o.Root, name))
	if err != nil {
		return nil // the install check reports a broken tree
	}
	for _, need := range man.Requires {
		if seen[need] {
			continue
		}
		seen[need] = true
		if s.settings.Revision(settings.SectionPlugins, need) != api.NoRevision {
			continue
		}
		if depth >= maxRequireDepth {
			return requireError(need, "the chain of required plugins is too long")
		}
		if err := s.installRequired(ctx, name, need, ack); err != nil {
			return err
		}
		if err := s.ensureRequiredAt(ctx, need, ack, depth+1, seen); err != nil {
			return err
		}
	}
	return nil
}

// installRequired installs the plugin need, which name requires, from omo's
// plugin list.
func (s *Server) installRequired(ctx context.Context, name, need, ack string) error {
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
	if err := s.checkPluginSource(ctx, want, ack); err != nil {
		return err
	}
	out, err := s.installPluginTree(ctx, want)
	if err != nil {
		return err
	}
	if err := s.settings.PutPluginIf(api.NoRevision, out); err != nil {
		if rmErr := pluginmanager.Remove(s.plugins.o, need); rmErr != nil {
			s.log.Printf("plugins: remove %s after its settings were refused: %v", need, rmErr)
		}
		return err
	}
	s.waitSettingsEvents(ctx)
	s.log.Printf("plugins: installed %s, which %s requires", need, name)
	return nil
}

// requireError is the refusal of an install whose required plugin cannot be
// provided.
func requireError(need, why string) error {
	e := api.Errorf(api.CodeValidation, "the plugin requires the plugin %s, and %s", pluginMessage(need), why)
	e.Details = api.FieldDetail{Field: "requires"}
	return e
}

package settings

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
)

func TestMemorySettings(t *testing.T) {
	d := Defaults().Memory
	if d.Mode != api.MemoryModeProvider || d.MaxGlobal != 20 || d.MaxPerProject != 20 {
		t.Fatalf("defaults %+v", d)
	}
	s, home, _ := openTest(t)
	path := filepath.Join(home, "settings.yaml")
	writeFile(t, path, "limits:\n  tasks: 2\n")
	s.Reload()
	if errs := s.Errors(); len(errs) != 0 || s.General().Memory != d {
		t.Fatalf("file without the key: errors %+v, memory %+v", errs, s.General().Memory)
	}
	writeFile(t, path, "memory:\n  mode: omo\n  max_global: 3\n")
	s.Reload()
	if got := s.General().Memory; got != (api.MemorySettings{Mode: api.MemoryModeOmo, MaxGlobal: 3, MaxPerProject: 20}) {
		t.Fatalf("memory %+v", got)
	}
	for content, want := range map[string]string{
		"memory:\n  mode: always\n":              "memory.mode must be provider, omo or off",
		"memory:\n  mode: \"\"\n":                "memory.mode",
		"memory:\n  max_global: 0\n":             "memory.max_global must be between 1 and 1000",
		"memory:\n  max_global: 1001\n":          "memory.max_global must be between 1 and 1000",
		"memory:\n  max_per_project: -1\n":       "memory.max_per_project must be between 1 and 1000",
		"memory:\n  max_per_project: \"many\"\n": "wrong type",
	} {
		writeFile(t, path, content)
		s.Reload()
		errs := s.Errors()
		if len(errs) != 1 || !strings.Contains(errs[0].Message, want) {
			t.Errorf("%q: errors %+v, want %q", content, errs, want)
		}
		if got := s.General().Memory; got.Mode != api.MemoryModeOmo || got.MaxGlobal != 3 {
			t.Errorf("%q: the settings became %+v", content, got)
		}
	}
}

func TestMemoryFieldErrors(t *testing.T) {
	for field, g := range map[string]func(*General){
		"memory.mode":            func(g *General) { g.Memory.Mode = "x" },
		"memory.max_global":      func(g *General) { g.Memory.MaxGlobal = 0 },
		"memory.max_per_project": func(g *General) { g.Memory.MaxPerProject = 1001 },
	} {
		v := Defaults()
		g(&v)
		err := v.Validate()
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%s: %v", field, err)
		}
	}
}

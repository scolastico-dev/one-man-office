package lspsetup

import (
	"errors"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/settings"
)

func TestEveryCatalogRegistrationIsValidAndUnique(t *testing.T) {
	s, err := settings.Open(t.TempDir(), settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	g := s.General()
	ids := map[string]bool{}
	for _, l := range Catalog() {
		if ids[l.ID] {
			t.Fatalf("language %s is listed twice", l.ID)
		}
		ids[l.ID] = true
		if l.Name == "" || l.Install == "" || l.Server.Name != l.ID {
			t.Fatalf("incomplete entry %+v", l)
		}
		if l.Server.Enabled || l.Detected || l.Path != "" {
			t.Fatalf("the catalog must not enable or detect anything: %+v", l)
		}
		g.LSP.Servers = append(g.LSP.Servers, l.Server)
	}
	if len(g.LSP.Servers) > 32 {
		t.Fatalf("%d registrations exceed what the settings accept", len(g.LSP.Servers))
	}
	if err := s.SetGeneralIf("", g); err != nil {
		t.Fatalf("the settings refuse the catalog: %v", err)
	}
}

func TestDetectOnlyLooksProgramsUp(t *testing.T) {
	var asked []string
	look := func(name string) (string, error) {
		asked = append(asked, name)
		if name == "gopls" {
			return "/usr/bin/gopls", nil
		}
		return "", errors.New("not found")
	}
	got := Detect(look)
	if len(asked) != len(got) {
		t.Fatalf("looked up %d commands for %d languages", len(asked), len(got))
	}
	for _, l := range got {
		if want := l.ID == "go"; l.Detected != want || (want && l.Path != "/usr/bin/gopls") || (!want && l.Path != "") {
			t.Fatalf("%s: detected %v at %q", l.ID, l.Detected, l.Path)
		}
	}
}

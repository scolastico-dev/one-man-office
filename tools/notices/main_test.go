package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestRelayNoticesCoverEveryLinkedModule derives the relay's modules from
// what ./cmd/omo-relay links, so a new dependency of the relay cannot be left
// out of RELAY_THIRD_PARTY_NOTICES.
func TestRelayNoticesCoverEveryLinkedModule(t *testing.T) {
	out := filepath.Join(t.TempDir(), "RELAY_THIRD_PARTY_NOTICES")
	err := run(options{out: out, target: "./cmd/omo-relay", program: "omo-relay", dir: filepath.Join("..", "..")})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"omo-relay includes the third-party software listed below",
		"Go standard library",
		"github.com/coder/websocket ",
		"github.com/coreos/go-oidc/v3 ",
		"github.com/go-jose/go-jose/v4 ",
		"golang.org/x/oauth2 ",
		"Apache License",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("relay notices lack %q", want)
		}
	}
	if strings.Contains(text, "omo itself is licensed") && !strings.Contains(text, "omo-relay itself") {
		t.Error("relay notices name the wrong program")
	}
	// The relay does not link the web app or modules only the core needs.
	for _, unwanted := range []string{"npm", "github.com/spf13/cobra"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("relay notices hold %q, which the relay does not link", unwanted)
		}
	}
}

// TestNestedLicencesOfLinkedPackagesAreIncluded checks, apart from the tool's
// own walk, that every licence file in a linked package's folder below its
// module root (go-jose's json package keeps a BSD licence of its own) has its
// text in the notices.
func TestNestedLicencesOfLinkedPackagesAreIncluded(t *testing.T) {
	root := filepath.Join("..", "..")
	out := filepath.Join(t.TempDir(), "RELAY_THIRD_PARTY_NOTICES")
	if err := run(options{out: out, target: "./cmd/omo-relay", program: "omo-relay", dir: root}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "list", "-deps", "-f", `{{with .Module}}{{if not .Main}}{{.Dir}}{{end}}{{end}}	{{.Dir}}`, "./cmd/omo-relay")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	listed, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for line := range strings.Lines(string(listed)) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(f) != 2 || f[0] == "" || f[0] == f[1] {
			continue
		}
		for dir := f[1]; dir != f[0] && len(dir) > len(f[0]); dir = filepath.Dir(dir) {
			files, err := licenceFiles(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range files {
				body, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				found++
				if !strings.Contains(string(raw), strings.TrimSpace(string(body))) {
					t.Errorf("notices lack the licence text of %s", filepath.Join(dir, name))
				}
			}
		}
	}
	if found == 0 {
		t.Error("no nested licence file found; go-jose's json package should have one")
	}
}

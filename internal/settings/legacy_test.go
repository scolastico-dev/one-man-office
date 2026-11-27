package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/api"
)

const legacyProfile = "cli: %s\ncommand: %s\nmodels:\n  m: {}\n"

func writeLegacyHome(t *testing.T, forceChat string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMO_HOME", home)
	writeFile(t, filepath.Join(home, "settings.yaml"), "agent_env:\n  FOO: bar\nlsp:\n  servers: []\n  debounce: 500ms\n  force_chat: "+forceChat+"\n")
	for _, p := range []struct{ name, cli string }{{"codex", "codex"}, {"claude", "claude"}, {"mine", "custom"}} {
		writeFile(t, filepath.Join(home, "profiles", p.name+".yaml"), strings.NewReplacer("%s", p.cli).Replace(legacyProfile))
	}
	return home
}

func TestLegacyEmptyForceChatLoadsWithoutErrors(t *testing.T) {
	home := writeLegacyHome(t, "[]")
	s, err := Open(home, Options{})
	if err != nil || len(s.Errors()) != 0 {
		t.Fatalf("open: %v, errors %v", err, s.Errors())
	}
	if s.General().AgentEnv["FOO"] != "bar" {
		t.Fatalf("the settings fell back to defaults: %+v", s.General().AgentEnv)
	}
	for _, p := range s.Profiles() {
		if p.LSPDelivery != api.LSPDeliveryAuto {
			t.Fatalf("%s got %q from an empty list", p.Name, p.LSPDelivery)
		}
	}
	data, err := os.ReadFile(filepath.Join(home, "settings.yaml"))
	if err != nil || strings.Contains(string(data), "force_chat") || !strings.Contains(string(data), "FOO") {
		t.Fatalf("settings.yaml after the move: %v\n%s", err, data)
	}
}

func TestLegacyForceChatListCarriesOverToTheProfiles(t *testing.T) {
	home := writeLegacyHome(t, "[codex, custom]")
	// A profile that already chose keeps its choice.
	writeFile(t, filepath.Join(home, "profiles", "mine.yaml"), "cli: custom\ncommand: mine\nlsp_delivery: mcp\nmodels:\n  m: {}\n")
	s, err := Open(home, Options{})
	if err != nil || len(s.Errors()) != 0 {
		t.Fatalf("open: %v, errors %v", err, s.Errors())
	}
	got := map[string]string{}
	for _, p := range s.Profiles() {
		got[p.Name] = p.LSPDelivery
	}
	if want := (map[string]string{"codex": "chat", "claude": "", "mine": "mcp"}); len(got) != 3 || got["codex"] != want["codex"] || got["claude"] != want["claude"] || got["mine"] != want["mine"] {
		t.Fatalf("profiles = %v, want %v", got, want)
	}
	// It is stored: a new start finds the choice in the profile file and no key.
	again, err := Open(home, Options{})
	if err != nil || len(again.Errors()) != 0 {
		t.Fatalf("reopen: %v, errors %v", err, again.Errors())
	}
	if p, _ := again.Profile("codex"); p.LSPDelivery != api.LSPDeliveryChat {
		t.Fatalf("codex after reopen = %q", p.LSPDelivery)
	}
	// Choosing automatic again is not undone by a later start.
	p, _ := again.Profile("codex")
	p.LSPDelivery = api.LSPDeliveryAuto
	if err := again.PutProfileIf("", p); err != nil {
		t.Fatal(err)
	}
	third, err := Open(home, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := third.Profile("codex"); p.LSPDelivery != api.LSPDeliveryAuto {
		t.Fatalf("codex = %q after choosing automatic", p.LSPDelivery)
	}
}

func TestLegacyForceChatInAHandEditedFileLoadsOnReload(t *testing.T) {
	s, home, _ := openTest(t)
	writeFile(t, filepath.Join(home, "profiles", "codex.yaml"), "cli: codex\ncommand: codex\nmodels:\n  m: {}\n")
	s.Reload()
	writeFile(t, filepath.Join(home, "settings.yaml"), "lsp:\n  force_chat: [codex]\n")
	s.Reload()
	if len(s.Errors()) != 0 {
		t.Fatalf("errors %v", s.Errors())
	}
	if p, _ := s.Profile("codex"); p.LSPDelivery != api.LSPDeliveryChat {
		t.Fatalf("codex = %q", p.LSPDelivery)
	}
}

func TestLegacyForceChatOfAnotherShapeIsStillRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMO_HOME", home)
	writeFile(t, filepath.Join(home, "settings.yaml"), "lsp:\n  force_chat: {a: b}\n")
	s, err := Open(home, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Errors()) == 0 {
		t.Fatal("a force_chat that is not a list loaded")
	}
}

func TestLegacySettingsExportChecksOut(t *testing.T) {
	s, _, _ := openTest(t)
	errs := s.CheckFiles(t.TempDir(), map[string][]byte{"settings.yaml": []byte("lsp:\n  servers: []\n  debounce: 500ms\n  force_chat: []\n")})
	if len(errs) != 0 {
		t.Fatalf("an export made by an earlier version is refused: %v", errs)
	}
}

package main

import (
	"os"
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

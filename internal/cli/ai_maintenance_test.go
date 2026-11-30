package cli

import (
	"path/filepath"
	"testing"
)

func TestAIMaintenance(t *testing.T) {
	e := startAI(t)
	path := filepath.Join(t.TempDir(), "created")
	contains(t, e.must("", "project", "create", path, "--name", "Created"), "Created")
	contains(t, e.must("", "project", "list"), path)
	contains(t, e.must("", "config", "reload"), "live settings reloaded")
	contains(t, e.must("", "project", "rescan"), "scan finished")
	if _, err := e.run("", "project", "add", path); err == nil {
		t.Fatal("duplicate registration accepted")
	}
}

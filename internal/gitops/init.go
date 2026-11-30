package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// InitRepository creates a local repository in a new folder. It refuses an
// existing destination and leaves the new folder in place on failure, so
// callers can report partial work without deleting anything. No commit,
// remote, hook or user configuration is created.
func (g *Git) InitRepository(ctx context.Context, path string) error {
	if err := g.checkDiscovery(path); err != nil {
		return err
	}
	if _, found := commonGitDir(filepath.Dir(path)); found {
		return fmt.Errorf("the parent folder is already inside a git repository")
	}
	if err := os.Mkdir(path, 0755); err != nil {
		return err
	}
	_, _, err := g.exec(cmdOpts{ctx: ctx, timeout: g.op, dir: path, env: []string{
		"GIT_DIR=" + filepath.Join(path, ".git"), "GIT_WORK_TREE=" + path,
		"GIT_COMMON_DIR=" + filepath.Join(path, ".git"),
		"GIT_CEILING_DIRECTORIES=" + filepath.Dir(path),
	}}, "init", "--quiet", "--template=", "--initial-branch=main")
	return err
}

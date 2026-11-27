//go:build !windows

package userterm

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/childenv"
	"github.com/scolastico-dev/one-man-office/internal/processtree"
)

// DefaultShell returns the user's default shell: the login shell of the
// account omo runs as, else $SHELL, else /bin/sh. $SHELL comes second because
// it names the shell that started omo, not the user's default: a server
// started by a login service, a script or another shell has none or a
// different one. Only an absolute path to an executable file counts.
func DefaultShell() (string, []string) {
	return pickShell(loginShell(), os.Getenv("SHELL"), usableShell), nil
}

// pickShell returns the first usable candidate, else /bin/sh.
func pickShell(account, env string, usable func(string) bool) string {
	for _, c := range []string{account, env} {
		if usable(c) {
			return c
		}
	}
	return "/bin/sh"
}

// usableShell reports whether p is an absolute path to an executable file
// that is a shell to type in (the "no login" placeholders are not).
func usableShell(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	switch filepath.Base(p) {
	case "nologin", "false", "true":
		return false
	}
	return executableFile(p)
}

// accountShell asks the account database: /etc/passwd first, then what the
// system's own tools say (getent covers LDAP and similar, dscl is macOS's
// directory, which has no passwd entries for ordinary users).
func accountShell() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	if data, err := os.ReadFile("/etc/passwd"); err == nil {
		if sh := passwdShell(data, u.Uid); sh != "" {
			return sh
		}
	}
	if out := runLookup("getent", "passwd", u.Uid); out != nil {
		if sh := passwdShell(out, u.Uid); sh != "" {
			return sh
		}
	}
	if u.Username != "" {
		if out := runLookup("dscl", ".", "-read", "/Users/"+u.Username, "UserShell"); out != nil {
			return dsclShell(out)
		}
	}
	return ""
}

// runLookup runs a lookup program and returns its output, nil when it is
// missing, fails or takes more than a few seconds.
func runLookup(name string, args ...string) []byte {
	path, err := exec.LookPath(name)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = childenv.Inherited()
	out, err := processtree.Output(cmd)
	if err != nil {
		return nil
	}
	return out
}

// passwdShell returns the shell field of the passwd line of uid.
func passwdShell(data []byte, uid string) string {
	if uid == "" {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) >= 7 && !strings.HasPrefix(f[0], "#") && f[2] == uid {
			return f[6]
		}
	}
	return ""
}

// dsclShell reads the answer of `dscl . -read /Users/<name> UserShell`.
func dsclShell(out []byte) string {
	for _, line := range bytes.Split(out, []byte("\n")) {
		if v, ok := strings.CutPrefix(string(line), "UserShell:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

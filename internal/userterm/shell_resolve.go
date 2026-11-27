package userterm

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ResolveShell turns the shell the user configured into the program to start:
// an absolute path to an executable file, or a bare program name found on
// PATH. A relative path with a folder in it is refused (it would depend on
// omo's working folder), and so is anything that is not an executable file.
func ResolveShell(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("no shell is configured")
	}
	if filepath.IsAbs(name) {
		if !executableFile(name) {
			return "", fmt.Errorf("%q is not an executable file", name)
		}
		return name, nil
	}
	if strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("%q must be an absolute path or a program name on PATH", name)
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%q was not found on PATH", name)
	}
	if !filepath.IsAbs(p) {
		if p, err = filepath.Abs(p); err != nil {
			return "", fmt.Errorf("%q was not found on PATH", name)
		}
	}
	return p, nil
}

// executableFile reports whether path is a regular file a process can run
// (on Windows every regular file counts: it has no execute bit).
func executableFile(path string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || st.Mode().Perm()&0o111 != 0
}

// loginShell returns the login shell of the account omo runs as, or "".
var loginShell = accountShell

// SetAccountShell replaces the lookup of the account's login shell and
// returns the function that puts the real one back. Tests of other packages
// use it so the shell a terminal starts does not depend on the machine's own
// user.
func SetAccountShell(f func() string) (restore func()) {
	old := loginShell
	loginShell = f
	return func() { loginShell = old }
}

//go:build !windows

package userterm

import (
	"os"
	"path/filepath"
	"testing"
)

const fishPasswd = `root:x:0:0:root:/root:/bin/bash
daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin
# a comment
jb:x:1000:1000:Jb,,,:/home/jb:/usr/bin/fish
short:line
`

func TestPasswdShellFindsTheAccountByUID(t *testing.T) {
	for _, c := range []struct {
		uid, want string
	}{{"1000", "/usr/bin/fish"}, {"0", "/bin/bash"}, {"1", "/usr/sbin/nologin"}, {"999", ""}, {"", ""}, {"10", ""}} {
		if got := passwdShell([]byte(fishPasswd), c.uid); got != c.want {
			t.Errorf("uid %q: got %q, want %q", c.uid, got, c.want)
		}
	}
}

func TestDsclShell(t *testing.T) {
	for in, want := range map[string]string{
		"UserShell: /opt/homebrew/bin/fish\n": "/opt/homebrew/bin/fish",
		"UserShell:   /bin/zsh":               "/bin/zsh",
		"UserShell:\n":                        "",
		"RealName: x\n":                       "",
		"":                                    "",
	} {
		if got := dsclShell([]byte(in)); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// The guard of the bug "omo's terminals start another shell than the user's
// default": the shell of the user's account wins over a $SHELL that only says
// which shell started omo (or is empty, as under a login-autostart service).
func TestPickShellStartsTheAccountShellWhateverSHELLSays(t *testing.T) {
	all := func(string) bool { return true }
	fish := "/usr/bin/fish"
	for _, env := range []string{"", "/bin/bash", "/bin/sh", "bash", "/usr/bin/zsh"} {
		if got := pickShell(fish, env, all); got != fish {
			t.Errorf("SHELL=%q: got %q, want %q", env, got, fish)
		}
	}
}

func TestPickShellFallsBackInOrder(t *testing.T) {
	usable := func(p string) bool { return p != "" && p != "/gone/fish" }
	for _, c := range []struct{ account, env, want string }{
		{"/gone/fish", "/usr/bin/zsh", "/usr/bin/zsh"},
		{"", "/usr/bin/zsh", "/usr/bin/zsh"},
		{"/gone/fish", "", "/bin/sh"},
		{"", "", "/bin/sh"},
		{"", "/gone/fish", "/bin/sh"},
	} {
		if got := pickShell(c.account, c.env, usable); got != c.want {
			t.Errorf("account %q SHELL %q: got %q, want %q", c.account, c.env, got, c.want)
		}
	}
}

func TestUsableShellRefusesWhatIsNoShell(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if !usableShell(write("fish", 0o755)) {
		t.Error("an executable file is a shell")
	}
	for name, p := range map[string]string{
		"nologin":        write("nologin", 0o755),
		"false":          write("false", 0o755),
		"not executable": write("plain", 0o644),
		"relative":       "fish",
		"empty":          "",
		"missing":        filepath.Join(dir, "missing"),
		"directory":      dir,
	} {
		if usableShell(p) {
			t.Errorf("%s: %q must not be usable", name, p)
		}
	}
}

// DefaultShell reads the account first and SHELL second; the account is
// replaced here so the result does not depend on the machine's own user.
func TestDefaultShellPrefersTheAccountShell(t *testing.T) {
	dir := t.TempDir()
	mk := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	fish, bash := mk("fish"), mk("bash")
	old := loginShell
	t.Cleanup(func() { loginShell = old })

	loginShell = func() string { return fish }
	t.Setenv("SHELL", bash)
	if cmd, _ := DefaultShell(); cmd != fish {
		t.Fatalf("account fish, SHELL bash: got %q", cmd)
	}
	t.Setenv("SHELL", "")
	if cmd, _ := DefaultShell(); cmd != fish {
		t.Fatalf("account fish, no SHELL: got %q", cmd)
	}
	loginShell = func() string { return "" }
	t.Setenv("SHELL", bash)
	if cmd, _ := DefaultShell(); cmd != bash {
		t.Fatalf("no account shell, SHELL bash: got %q", cmd)
	}
}

func TestResolveShell(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "fish")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if got, err := ResolveShell(exe); err != nil || got != exe {
		t.Errorf("absolute: %q, %v", got, err)
	}
	if got, err := ResolveShell("fish"); err != nil || got != exe {
		t.Errorf("by name on PATH: %q, %v", got, err)
	}
	for _, bad := range []string{plain, filepath.Join(dir, "missing"), "nosuchshell", "./fish", "a/b", "fish -l", "  "} {
		if got, err := ResolveShell(bad); err == nil {
			t.Errorf("%q resolved to %q", bad, got)
		}
	}
}

func TestOpenStartsTheConfiguredShell(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	sh := filepath.Join(dir, "myshell")
	if err := os.WriteFile(sh, []byte("#!/bin/sh\necho started > "+out+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	configured := ""
	m := New(Options{
		Shell:      script("exit 0"), // the default must not be used
		Configured: func() string { return configured },
	})
	t.Cleanup(func() { m.CloseAll(2 * 1e9) })

	configured = sh
	if _, err := m.Open(Spec{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the configured shell ran", func() bool { _, err := os.Stat(out); return err == nil })

	configured = filepath.Join(dir, "missing")
	if _, err := m.Open(Spec{Dir: dir}); err == nil {
		t.Fatal("a configured shell that does not exist must refuse the terminal, not start another shell")
	}
}

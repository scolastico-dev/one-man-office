// Command notices writes THIRD_PARTY_NOTICES: the licence texts of the Go
// standard library and of every Go module linked into omo on any release
// platform, read from the module cache, followed by those of the npm
// packages in the web app's bundle, which the web build writes to
// web/third-party-notices.txt. A module or package without a licence file
// is an error, so the file is complete or not written.
//
// With -pkg and -program it writes the notices of another program of the
// repository instead, derived from what that program links. The standalone
// relay, which has no web app:
//
//	go run ./tools/notices -pkg ./cmd/omo-relay -program omo-relay -web= -o RELAY_THIRD_PARTY_NOTICES
//
// Run from the repository root: go run ./tools/notices -o THIRD_PARTY_NOTICES
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// platforms are the GOOS values of the release builds; their dependencies
// differ.
var platforms = []string{"linux", "darwin", "windows"}

var licenceFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents)([-._].*)?$`)

// module is one linked Go module. nested holds the folders below its root
// of linked packages, which may keep a licence of their own (go-jose's json
// package is a fork of encoding/json under another licence).
type module struct {
	path, version, dir string
	nested             map[string]bool
}

// options say which program's notices to write.
type options struct {
	out     string // file to write
	web     string // npm notices of the web build; empty leaves the web app out
	target  string // package whose linked modules are listed
	program string // name used in the header
	dir     string // repository root go list runs in; empty is the current folder
}

func main() {
	var o options
	flag.StringVar(&o.out, "o", "THIRD_PARTY_NOTICES", "file to write")
	flag.StringVar(&o.web, "web", "web/third-party-notices.txt", "the npm notices of the web build; empty to leave the web app out")
	flag.StringVar(&o.target, "pkg", "./cmd/omo", "the main package whose linked modules are listed")
	flag.StringVar(&o.program, "program", "omo", "the program the notices are for")
	flag.Parse()
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func run(o options) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s includes the third-party software listed below. Each entry\n"+
		"gives its name, version and licence text. %s itself is licensed under\n"+
		"AGPL-3.0-or-later; see LICENSE and NOTICE.\n\n", o.program, o.program)

	goroot, err := goEnv("GOROOT")
	if err != nil {
		return err
	}
	goVersion, err := goEnv("GOVERSION")
	if err != nil {
		return err
	}
	if err := section(&b, "Go standard library", goVersion, "Go", goroot, []string{"LICENSE", "PATENTS"}); err != nil {
		return err
	}
	mods, err := modules(o.dir, o.target)
	if err != nil {
		return err
	}
	for _, m := range mods {
		files, err := licenceFiles(m.dir)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			return fmt.Errorf("%s %s has no licence file in %s", m.path, m.version, m.dir)
		}
		if err := section(&b, m.path, m.version, "Go module", m.dir, files); err != nil {
			return err
		}
		for _, rel := range slices.Sorted(maps.Keys(m.nested)) {
			dir := filepath.Join(m.dir, filepath.FromSlash(rel))
			files, err := licenceFiles(dir)
			if err != nil {
				return err
			}
			if len(files) == 0 {
				continue
			}
			if err := section(&b, m.path+"/"+rel, m.version, "Go module, licence of a package inside it", dir, files); err != nil {
				return err
			}
		}
	}
	if o.web != "" {
		raw, err := os.ReadFile(o.web)
		if err != nil {
			return fmt.Errorf("%w (build the web app first: make web)", err)
		}
		b.Write(raw)
	}
	return os.WriteFile(o.out, b.Bytes(), 0o644)
}

func goEnv(name string) (string, error) {
	raw, err := exec.Command("go", "env", name).Output()
	if err != nil {
		return "", fmt.Errorf("go env %s: %w", name, err)
	}
	return strings.TrimSpace(string(raw)), nil
}

// modules lists the modules linked into the package target on every platform.
func modules(dir, target string) ([]module, error) {
	seen := map[string]module{}
	for _, goos := range platforms {
		cmd := exec.Command("go", "list", "-deps", "-f",
			`{{with .Module}}{{if not .Main}}{{with .Replace}}{{.Path}}	{{.Version}}	{{.Dir}}{{else}}{{.Path}}	{{.Version}}	{{.Dir}}{{end}}	{{$.Dir}}{{end}}{{end}}`,
			target)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")
		cmd.Stderr = os.Stderr
		raw, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list for %s: %w", goos, err)
		}
		for line := range strings.Lines(string(raw)) {
			f := strings.Split(strings.TrimSpace(line), "\t")
			if len(f) != 4 {
				continue
			}
			if f[2] == "" {
				return nil, fmt.Errorf("%s %s is not in the module cache (go mod download)", f[0], f[1])
			}
			key := f[0] + "@" + f[1]
			m, ok := seen[key]
			if !ok {
				m = module{path: f[0], version: f[1], dir: f[2], nested: map[string]bool{}}
			}
			// Every folder from the package up to, not including, the module root.
			for dir := f[3]; len(dir) > len(f[2]); dir = filepath.Dir(dir) {
				rel, err := filepath.Rel(f[2], dir)
				if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
					break
				}
				m.nested[filepath.ToSlash(rel)] = true
			}
			seen[key] = m
		}
	}
	if len(seen) == 0 {
		return nil, errors.New("go list found no module")
	}
	out := make([]module, 0, len(seen))
	for _, m := range seen {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b module) int { return strings.Compare(strings.ToLower(a.path), strings.ToLower(b.path)) })
	return out, nil
}

func licenceFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && licenceFile.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

func section(b *bytes.Buffer, name, version, kind, dir string, files []string) error {
	fmt.Fprintf(b, "%s\n%s %s (%s)\n%s\n", strings.Repeat("=", 72), name, version, kind, strings.Repeat("-", 72))
	for i, f := range files {
		raw, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return err
		}
		if i > 0 {
			b.WriteString("\n")
		}
		b.Write(bytes.TrimRight(raw, "\n\r\t "))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	return nil
}

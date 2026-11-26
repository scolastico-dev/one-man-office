package testguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The shell fixture's environment boundary is a map of variables, so it is
// tested on every platform. A gate in these files is allowed only around a
// real consumer, and a consumer whose program is missing fails with the way to
// install it: a missing dependency is not a platform that lacks a capability.
var shellFixtureFiles = []string{
	"internal/childenv/childenvtest/shell_test.go",
	"internal/childenv/childenvtest/shell_unix_test.go",
	"internal/server/shell_env_test.go",
	"internal/server/shell_isolation_test.go",
}

// retainedSkips lists every skip these files may keep, with the one capability
// it names: Bash 3.2 has no BASHOPTS variable to consume.
var retainedSkips = map[string]string{
	"internal/childenv/childenvtest/shell_unix_test.go": "Bash lacks BASHOPTS",
}

func repoFile(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join("..", "..", filepath.FromSlash(name))
}

func TestShellFixtureGatesStayNarrow(t *testing.T) {
	for _, name := range shellFixtureFiles {
		raw, err := os.ReadFile(repoFile(t, name))
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, raw, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		skips := 0
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !strings.HasPrefix(sel.Sel.Name, "Skip") {
				return true
			}
			skips++
			if want := retainedSkips[name]; want == "" || !strings.Contains(string(raw[call.Pos()-1:call.End()-1]), want) {
				t.Errorf("%s: a skip that is not the retained %q capability gate", name, want)
			}
			return true
		})
		if want := retainedSkips[name]; want != "" && skips != 1 {
			t.Errorf("%s: want exactly one retained skip, found %d", name, skips)
		}
		// Only consumers that need a POSIX shell are Unix-only.
		constrained := strings.Contains(string(raw), "//go:build")
		unixOnly := strings.HasSuffix(name, "_unix_test.go") || strings.HasSuffix(name, "shell_isolation_test.go")
		if constrained != unixOnly {
			t.Errorf("%s: build constraint present = %v; only the real-shell consumer files may carry one", name, constrained)
		}
	}
}

// Every Linux job running the Go suite needs the shells the shell fixtures
// drive. Follow the shared setup action rather than accepting setup in an
// unrelated job, or a setup step placed after the tests.
type ciStep struct {
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	If   string            `yaml:"if"`
	With map[string]string `yaml:"with"`
}

func goSuite(run string) bool {
	return strings.Contains(run, "make check") || strings.Contains(run, "go test ./...") || strings.Contains(run, "scripts/stress/ci.sh")
}

func shellsBeforeSuite(steps []ciStep, shared []ciStep) bool {
	update, installed := false, false
	for _, step := range steps {
		if step.Uses == "./.github/actions/setup" && step.With["shells"] == "true" {
			// This input is explicitly enabled by the caller. Other conditional
			// action steps cannot establish this job's shell prerequisites.
			var enabled []ciStep
			for _, part := range shared {
				if part.If == "" || part.If == "inputs.shells == 'true'" {
					enabled = append(enabled, part)
				}
			}
			if shellsBeforeSuite(append(enabled, ciStep{Run: "make check"}), nil) {
				installed = true
			}
		}
		if strings.Contains(step.Run, "sudo apt-get update") {
			update = true
		}
		if strings.Contains(step.Run, "sudo apt-get install -y --no-install-recommends bash zsh") {
			// When both occur in one run block their order still matters.
			installAt := strings.Index(step.Run, "sudo apt-get install")
			updateAt := strings.Index(step.Run, "sudo apt-get update")
			if update && (updateAt < 0 || updateAt < installAt) {
				installed = true
			}
		}
		if goSuite(step.Run) && !installed {
			return false
		}
	}
	return installed
}

func TestWorkflowsThatRunTheGoSuiteInstallShells(t *testing.T) {
	files, err := filepath.Glob(repoFile(t, ".github/workflows/*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows found: %v", err)
	}
	raw, err := os.ReadFile(repoFile(t, ".github/actions/setup/action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var action struct {
		Runs struct {
			Steps []ciStep `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(raw, &action); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var workflow struct {
			Jobs map[string]struct {
				RunsOn string   `yaml:"runs-on"`
				Steps  []ciStep `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal(raw, &workflow); err != nil {
			t.Fatal(err)
		}
		for name, job := range workflow.Jobs {
			// The real shell consumers are Unix-only; Windows tests exercise their
			// platform-independent environment boundary without starting POSIX shells.
			if strings.HasPrefix(job.RunsOn, "windows-") {
				continue
			}
			for _, step := range job.Steps {
				if goSuite(step.Run) && !shellsBeforeSuite(job.Steps, action.Runs.Steps) {
					t.Errorf("%s job %s runs the Go suite without updating apt and installing bash/zsh first", filepath.Base(file), name)
					break
				}
			}
		}
	}
}

func TestShellSetupGuardRejectsMissingLateOrDisabledSetup(t *testing.T) {
	shared := []ciStep{{If: "inputs.shells == 'true'", Run: "sudo apt-get update\nsudo apt-get install -y --no-install-recommends bash zsh"}}
	setup := ciStep{Uses: "./.github/actions/setup", With: map[string]string{"shells": "true"}}
	suite := ciStep{Run: "make check"}
	if !shellsBeforeSuite([]ciStep{setup, suite}, shared) {
		t.Fatal("shared setup was not followed")
	}
	for name, steps := range map[string][]ciStep{
		"missing":  {suite},
		"late":     {suite, setup},
		"disabled": {{Uses: setup.Uses, With: map[string]string{"shells": "false"}}, suite},
	} {
		if shellsBeforeSuite(steps, shared) {
			t.Errorf("%s shell preparation was accepted", name)
		}
	}
	if shellsBeforeSuite([]ciStep{setup, suite}, []ciStep{{Run: "sudo apt-get install -y --no-install-recommends bash zsh\nsudo apt-get update"}}) {
		t.Fatal("stale apt index accepted")
	}
}

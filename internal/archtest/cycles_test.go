package archtest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// These guards inspect the dependency graph rather than the spelling or order
// of YAML lines. Publishing must inherit the success of every check and build.
type cycleWorkflow struct {
	On struct {
		WorkflowCall struct {
			Inputs map[string]struct {
				Type     string `yaml:"type"`
				Required bool   `yaml:"required"`
				Default  string `yaml:"default"`
			} `yaml:"inputs"`
		} `yaml:"workflow_call"`
	} `yaml:"on"`
	Jobs map[string]cycleJob `yaml:"jobs"`
}

type cycleJob struct {
	Uses            string            `yaml:"uses"`
	Needs           yaml.Node         `yaml:"needs"`
	If              string            `yaml:"if"`
	ContinueOnError string            `yaml:"continue-on-error"`
	With            map[string]string `yaml:"with"`
	Strategy        struct {
		Matrix struct {
			Include []map[string]string `yaml:"include"`
			Shard   []int               `yaml:"shard"`
		} `yaml:"matrix"`
	} `yaml:"strategy"`
	Steps []cycleStep `yaml:"steps"`
}

type cycleStep struct {
	Uses            string            `yaml:"uses"`
	Run             string            `yaml:"run"`
	If              string            `yaml:"if"`
	ContinueOnError string            `yaml:"continue-on-error"`
	With            map[string]string `yaml:"with"`
}

func readCycleWorkflow(t *testing.T, name string) cycleWorkflow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", name+".yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow cycleWorkflow
	if err := yaml.Unmarshal(raw, &workflow); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return workflow
}

func cycleNeeds(job cycleJob) []string {
	if job.Needs.Kind == yaml.ScalarNode {
		return []string{job.Needs.Value}
	}
	var needs []string
	for _, item := range job.Needs.Content {
		needs = append(needs, item.Value)
	}
	return needs
}

var cycleStatusOverride = regexp.MustCompile(`(?i)\b(always|cancelled|failure|success)\s*\(`)

// Status overrides can run a descendant after a failed or skipped dependency.
// Keep the normal success gate, including at intermediate jobs, and do not
// turn failed matrix legs or publishing steps into successful jobs.
func cycleSuccessGate(jobs map[string]cycleJob, publisher string, required ...string) error {
	seen, visiting := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(name string) error {
		if visiting[name] {
			return fmt.Errorf("dependency cycle at %s", name)
		}
		if seen[name] {
			return nil
		}
		job, ok := jobs[name]
		if !ok {
			return fmt.Errorf("missing job %s", name)
		}
		if (cycleStatusOverride.MatchString(job.If) && cycleExpression(job.If) != "success()") || (job.ContinueOnError != "" && job.ContinueOnError != "false") {
			return fmt.Errorf("%s can bypass a failed dependency or job", name)
		}
		for _, step := range job.Steps {
			if step.ContinueOnError != "" && step.ContinueOnError != "false" {
				return fmt.Errorf("%s can ignore a failed step", name)
			}
			if cycleStepPublishes(step) && cycleStatusOverride.MatchString(step.If) && cycleExpression(step.If) != "success()" {
				return fmt.Errorf("%s can publish after an earlier step failed", name)
			}
		}
		visiting[name] = true
		for _, parent := range cycleNeeds(job) {
			if err := visit(parent); err != nil {
				return err
			}
		}
		visiting[name] = false
		seen[name] = true
		return nil
	}
	if err := visit(publisher); err != nil {
		return err
	}
	for _, name := range required {
		if name == publisher || !seen[name] {
			return fmt.Errorf("%s does not depend on %s", publisher, name)
		}
	}
	return nil
}

func TestPublishingEntryPointsUseSharedCycle(t *testing.T) {
	for _, name := range []string{"nightly", "release"} {
		workflow := readCycleWorkflow(t, name)
		job := workflow.Jobs["cycle"]
		if job.Uses != "./.github/workflows/cycle.yml" || job.With["channel"] != name {
			t.Errorf("%s must publish through the reusable cycle with its channel", name)
		}
		if err := cycleSuccessGate(workflow.Jobs, "cycle"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCycleWaitsForEveryCheckAndBuildBeforePublishing(t *testing.T) {
	workflow := readCycleWorkflow(t, "cycle")
	for _, name := range []string{"channel", "version"} {
		input := workflow.On.WorkflowCall.Inputs[name]
		if input.Type != "string" || !input.Required {
			t.Errorf("cycle must require its %s input", name)
		}
	}
	for name, file := range map[string]string{"checks": "checks", "binaries": "build-binaries", "ui-desktop": "ui-desktop", "ui-android": "ui-android"} {
		if workflow.Jobs[name].Uses != "./.github/workflows/"+file+".yml" {
			t.Errorf("cycle must run reusable %s before publishing", file)
		}
	}
	needs := cycleNeeds(workflow.Jobs["ready"])
	slices.Sort(needs)
	if !slices.Equal(needs, []string{"binaries", "checks", "ui-android", "ui-desktop"}) {
		t.Errorf("ready must join every check and build, got %v", needs)
	}
	if condition := cycleExpression(workflow.Jobs["ready"].If); condition != "" && condition != "success()" {
		t.Errorf("ready must use the default success gate, got %q", condition)
	}
	for _, publisher := range []string{"assets", "publish-container"} {
		if err := cycleSuccessGate(workflow.Jobs, publisher, "ready", "metadata", "checks", "binaries", "ui-desktop", "ui-android"); err != nil {
			t.Errorf("%s: %v", publisher, err)
		}
	}
	if !cycleJobPublishes(workflow.Jobs["assets"]) {
		t.Error("the gated assets job must attach the completed release artifacts")
	}
	if workflow.Jobs["publish-container"].Uses != "./.github/workflows/publish-container.yml" {
		t.Error("cycle must gate the reusable container publisher")
	}
}

func TestCycleBuildWorkflowsPropagateFailures(t *testing.T) {
	for _, name := range []string{"build-binaries", "ui-desktop", "ui-android", "containers"} {
		workflow := readCycleWorkflow(t, name)
		if len(workflow.Jobs) == 0 {
			t.Errorf("%s has no build jobs", name)
		}
		for job := range workflow.Jobs {
			if err := cycleSuccessGate(workflow.Jobs, job); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

// These mutations exercise the guard on the real workflow graph. In
// particular, a transitive dependency alone does not prevent always() or
// !cancelled() from publishing after the dependency failed.
func TestCycleGateRejectsFailureBypasses(t *testing.T) {
	workflow := readCycleWorkflow(t, "cycle")
	needs := func(names ...string) yaml.Node {
		node := yaml.Node{Kind: yaml.SequenceNode}
		for _, name := range names {
			node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: name})
		}
		return node
	}
	for _, change := range []struct {
		name string
		job  string
		edit func(*cycleJob)
	}{
		{"assets omit ready", "assets", func(job *cycleJob) { job.Needs = needs("metadata") }},
		{"container omits ready", "publish-container", func(job *cycleJob) { job.Needs = needs("metadata") }},
		{"ready omits checks", "ready", func(job *cycleJob) { job.Needs = needs("binaries", "ui-desktop", "ui-android") }},
		{"ready omits UI build", "ready", func(job *cycleJob) { job.Needs = needs("checks", "binaries", "ui-desktop") }},
		{"assets always run", "assets", func(job *cycleJob) { job.If = "${{ always() }}" }},
		{"container ignores failure", "publish-container", func(job *cycleJob) { job.If = "!cancelled()" }},
		{"ready ignores failure", "ready", func(job *cycleJob) { job.If = "always()" }},
		{"success overridden by true", "assets", func(job *cycleJob) { job.If = "success() || true" }},
		{"upload ignores earlier failed step", "assets", func(job *cycleJob) {
			for i, step := range job.Steps {
				if cycleStepPublishes(step) {
					job.Steps[i].If = "always()"
				}
			}
		}},
		{"checks ignore failure", "checks", func(job *cycleJob) { job.ContinueOnError = "true" }},
		{"UI build ignores failure", "ui-android", func(job *cycleJob) { job.ContinueOnError = "true" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			jobs := make(map[string]cycleJob, len(workflow.Jobs))
			for name, job := range workflow.Jobs {
				job.Steps = slices.Clone(job.Steps)
				jobs[name] = job
			}
			job := jobs[change.job]
			change.edit(&job)
			jobs[change.job] = job
			publisher := "assets"
			if change.job == "publish-container" {
				publisher = change.job
			}
			if err := cycleSuccessGate(jobs, publisher, "ready", "metadata", "checks", "binaries", "ui-desktop", "ui-android"); err == nil {
				t.Fatal("a publishing path that bypasses a failed check or build was accepted")
			}
		})
	}
}

func cycleExpression(value string) string {
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(value), "${{"), "}}"))
}

func TestCycleEnablesAllSharedChecks(t *testing.T) {
	checks := readCycleWorkflow(t, "checks")
	cycle := readCycleWorkflow(t, "cycle")
	for _, name := range []string{"go-checks", "board-checks", "browser-tests", "windows-tests", "containers"} {
		job, ok := checks.Jobs[name]
		if !ok {
			t.Errorf("shared checks omit %s", name)
			continue
		}
		condition := cycleExpression(job.If)
		if condition != "" {
			if !strings.HasPrefix(condition, "inputs.") || strings.ContainsAny(condition, " &|!=()") {
				t.Errorf("%s must be enabled by one reusable input, got %q", name, condition)
				continue
			}
			inputName := strings.TrimPrefix(condition, "inputs.")
			input := checks.On.WorkflowCall.Inputs[inputName]
			if input.Type != "boolean" || input.Default != "true" {
				t.Errorf("%s must default to enabled", name)
			}
			if value, set := cycle.Jobs["checks"].With[inputName]; set && value != "true" {
				t.Errorf("cycle disables %s with %s=%q", name, inputName, value)
			}
		}
		if err := cycleSuccessGate(checks.Jobs, name); err != nil {
			t.Errorf("checks: %v", err)
		}
	}
	if checks.Jobs["containers"].Uses != "./.github/workflows/containers.yml" {
		t.Error("shared checks must include the reusable container checks")
	}
	if !slices.Equal(checks.Jobs["browser-tests"].Strategy.Matrix.Shard, []int{1, 2, 3, 4}) {
		t.Error("shared checks must include every browser shard")
	}
}

// Find writes as well as reusable calls: adding an independent publish job to
// either wrapper or a UI workflow must not reopen the original race.
var cyclePublicWrite = regexp.MustCompile(`(?m)\bgh\s+release\s+(upload|create|edit|delete)\b|\bgit\s+push\b|\bdocker\s+(push|buildx\s+imagetools\s+create)\b`)

func cycleJobPublishes(job cycleJob) bool {
	for _, step := range job.Steps {
		if cycleStepPublishes(step) {
			return true
		}
	}
	return false
}

func cycleStepPublishes(step cycleStep) bool {
	if cyclePublicWrite.MatchString(step.Run) || strings.HasPrefix(step.Uses, "softprops/action-gh-release@") || strings.HasPrefix(step.Uses, "ncipollo/release-action@") {
		return true
	}
	return strings.HasPrefix(step.Uses, "docker/build-push-action@") &&
		((step.With["push"] != "" && step.With["push"] != "false") || strings.Contains(step.With["outputs"], "push=true") || strings.Contains(step.With["outputs"], "type=registry"))
}

func TestAllPublishingPathsStayInsideTheCycle(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", ".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".yml")
		workflow := readCycleWorkflow(t, name)
		for jobName, job := range workflow.Jobs {
			if cycleJobPublishes(job) {
				switch {
				case name == "cycle" && jobName == "assets":
				case name == "publish-container":
					if err := cycleSuccessGate(workflow.Jobs, jobName); err != nil {
						t.Errorf("%s/%s: %v", name, jobName, err)
					}
				case name == "release" && jobName == "sync-plugin-release":
					if !slices.Contains(cycleNeeds(job), "cycle") {
						t.Error("plugin release sync must wait for the cycle")
					}
					condition := cycleExpression(job.If)
					if !strings.Contains(condition, "needs.cycle.result == 'success'") || !strings.Contains(condition, "github.event_name == 'workflow_dispatch'") || !strings.Contains(condition, "needs.cycle.result == 'skipped'") {
						t.Error("plugin sync may bypass the cycle only for a manual run with a skipped cycle")
					}
				default:
					t.Errorf("%s/%s publishes outside the cycle gate", name, jobName)
				}
			}
			switch job.Uses {
			case "./.github/workflows/publish-container.yml":
				if name != "cycle" || jobName != "publish-container" {
					t.Errorf("%s/%s calls container publishing outside the cycle gate", name, jobName)
				}
			case "./.github/workflows/cycle.yml":
				if (name != "release" && name != "nightly") || jobName != "cycle" {
					t.Errorf("unexpected publishing entry point %s/%s", name, jobName)
				}
			}
		}
	}
}

func TestNativeUIBuildsOnlyUploadWorkflowArtifacts(t *testing.T) {
	for _, name := range []string{"ui-desktop", "ui-android"} {
		workflow := readCycleWorkflow(t, name)
		for jobName, job := range workflow.Jobs {
			if cycleJobPublishes(job) {
				t.Errorf("%s/%s publishes before the cycle is ready", name, jobName)
			}
			uploads := 0
			for _, step := range job.Steps {
				if strings.HasPrefix(step.Uses, "actions/upload-artifact@") {
					uploads++
					if step.With["if-no-files-found"] != "error" {
						t.Errorf("%s/%s must fail when its output artifact is missing", name, jobName)
					}
				}
			}
			if uploads == 0 {
				t.Errorf("%s/%s does not hand its build to the cycle as an artifact", name, jobName)
			}
		}
	}
	desktop := readCycleWorkflow(t, "ui-desktop").Jobs["desktop"]
	var platforms []string
	for _, leg := range desktop.Strategy.Matrix.Include {
		platforms = append(platforms, leg["platform"]+"/"+leg["arch"])
	}
	slices.Sort(platforms)
	if !slices.Equal(platforms, []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64"}) {
		t.Errorf("desktop artifacts must cover every supported platform exactly once, got %v", platforms)
	}
}

package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/agentsetup"
	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/lspsetup"
	"github.com/scolastico-dev/one-man-office/internal/prompts"
	"github.com/scolastico-dev/one-man-office/internal/session"
	"github.com/scolastico-dev/one-man-office/internal/settings"
	"github.com/scolastico-dev/one-man-office/internal/skillsets"
)

// envCheckLimit bounds one check of the agent environment as a whole.
const envCheckLimit = 30 * time.Second

// setupState is the state of the agent setup routes.
type setupState struct {
	// envCheck is held while an environment check runs: from the request
	// until its commands have ended, also when the answer was sent earlier
	// because the check ran past its limit.
	envCheck sync.Mutex
	// commandTimeout replaces session.DefaultCommandTimeout and checkLimit
	// envCheckLimit when set; tests only.
	commandTimeout time.Duration
	checkLimit     time.Duration
	// checkExpired replaces the check timer in tests, so expiry can follow
	// a command-start barrier instead of racing process scheduling.
	checkExpired <-chan time.Time
	// lspLookPath replaces exec.LookPath for the language-server detection
	// when set; tests only.
	lspLookPath func(string) (string, error)
}

// registerSetup adds the routes that detect agent programs, check the agent
// environment and preview prompts. All of them are the user's only: they run
// the user's commands or write profiles that start programs.
func (s *Server) registerSetup(mux *http.ServeMux) {
	s.registerRoutes(mux, []apiRoute{
		{"POST /api/agent-setup/detect", s.postDetect, userOnly},
		{"POST /api/settings/agent-env/check", s.postEnvCheck, userOnly},
		{"POST /api/settings/lsp/detect", s.postLSPDetect, userOnly},
		{"POST /api/prompts/{name}/preview", s.postPromptPreview, userOnly},
		{"POST /api/profiles/{name}/catalog-models", s.postCatalogModels, userOnly},
	})
}

// postLSPDetect answers the catalog of common languages with the language
// servers found on PATH (looked up through lspLookPath, never run).
func (s *Server) postLSPDetect(w http.ResponseWriter, r *http.Request) {
	var req struct{}
	if err := decodeSettings(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	look := s.setup.lspLookPath
	if look == nil {
		look = exec.LookPath
	}
	writeJSON(w, http.StatusOK, api.LSPCatalog{Languages: lspsetup.Detect(look)})
}

// ---- detection ----

// isFirstStart reports whether the settings in root have never been opened:
// settings.yaml, which the settings store writes when it first opens a home,
// does not exist, and the profiles folder holds nothing. (The folder itself
// is no sign: every omo command creates the home's folders.) Anything else,
// also a file that cannot be checked, is no first start.
func isFirstStart(root string) bool {
	if _, err := os.Lstat(filepath.Join(root, "settings.yaml")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	entries, err := os.ReadDir(filepath.Join(root, "profiles"))
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	return err == nil && len(entries) == 0
}

// detectAtFirstStart applies the detection plan once, at a first start (see
// isFirstStart) with Options.DetectAgents set. Each action is logged in one line; a write
// that fails is also shown as an invalid-settings event on the profiles
// folder. It never fails the start.
func (s *Server) detectAtFirstStart() {
	res, failures := s.detectAgents(s.opts.DetectAgents)
	for _, f := range res.Found {
		s.log.Printf("agent detection: found %s at %s", f.Command, f.Path)
	}
	for _, name := range res.Created {
		s.log.Printf("agent detection: created the profile %s", name)
	}
	for _, name := range res.Assigned {
		s.log.Printf("agent detection: assigned models to the role %s", name)
	}
	for _, line := range res.Skipped {
		s.log.Printf("agent detection: %s", line)
	}
	for _, line := range failures {
		s.emitSettingsInvalid(filepath.Join(s.opts.Layout.Root, "profiles"), "agent detection: "+line)
	}
}

// detectAgents looks for the agent programs omo knows through lookPath (nil:
// the real PATH), writes a profile for each one whose CLI has no profile yet
// and assigns models to the roles that have none. It never changes an
// existing profile or a role that has models, and never runs a program it
// finds. A write refused because the file changed meanwhile, or that fails,
// is reported in Skipped; failures lists the failed writes again.
func (s *Server) detectAgents(lookPath func(string) (string, error)) (res api.DetectResult, failures []string) {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	// The revisions are taken before the roles are read: a role changed in
	// between is refused by its guarded write instead of overwritten.
	revs := map[string]string{}
	for _, name := range settings.RoleNames {
		revs[name] = s.settings.Revision(settings.SectionRoles, name)
	}
	plan := agentsetup.Detect(lookPath, s.settings.Profiles(), s.settings.Roles())
	res = api.DetectResult{Found: []api.DetectedCLI{}, Created: []string{}, Assigned: []string{}, Skipped: []string{}}
	res.Skipped = append(res.Skipped, plan.Skipped...)
	for _, f := range plan.Found {
		res.Found = append(res.Found, api.DetectedCLI{CLI: f.CLI, Command: f.Command, Path: f.Path})
	}
	for _, p := range plan.Profiles {
		err := s.settings.PutProfileIf(settings.NoRevision, p)
		switch {
		case err == nil:
			res.Created = append(res.Created, p.Name)
		case hasCode(err, api.CodeStaleSettings):
			res.Skipped = append(res.Skipped, fmt.Sprintf("Found %s, but a profile named %s was created meanwhile, so it was left as it is.", p.Command, p.Name))
		default:
			line := fmt.Sprintf("Found %s, but the profile %s could not be written: %s", p.Command, p.Name, errorMessage(err))
			res.Skipped = append(res.Skipped, line)
			failures = append(failures, line)
		}
	}
	for _, r := range plan.Roles {
		// Only models of profiles written now.
		r.Models = slices.DeleteFunc(slices.Clone(r.Models), func(id string) bool {
			profile, _, _ := strings.Cut(id, "/")
			return !slices.Contains(res.Created, profile)
		})
		if len(r.Models) == 0 {
			continue
		}
		err := s.settings.PutRoleIf(revs[r.Name], r)
		switch {
		case err == nil:
			res.Assigned = append(res.Assigned, r.Name)
		case hasCode(err, api.CodeStaleSettings):
			res.Skipped = append(res.Skipped, fmt.Sprintf("The role %s changed meanwhile, so no models were assigned to it.", r.Name))
		default:
			line := fmt.Sprintf("The role %s could not be written: %s", r.Name, errorMessage(err))
			res.Skipped = append(res.Skipped, line)
			failures = append(failures, line)
		}
	}
	return res, failures
}

func hasCode(err error, code string) bool {
	var ae *api.Error
	return errors.As(err, &ae) && ae.Code == code
}

// errorMessage is the message of an API error without its code.
func errorMessage(err error) string {
	var ae *api.Error
	if errors.As(err, &ae) {
		return ae.Message
	}
	return err.Error()
}

func (s *Server) postDetect(w http.ResponseWriter, r *http.Request) {
	var req struct{}
	if err := decodeSettings(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	res, _ := s.detectAgents(s.opts.DetectAgents)
	s.waitSettingsEvents(r.Context())
	writeJSON(w, http.StatusOK, res)
}

// postCatalogModels adds to one profile the catalog's models for its CLI
// that it does not have (by model name). It never changes or removes a model
// the profile has, nor its command, arguments or environment, and touches no
// role. If-Match guards it as a profile write; without it the write is
// guarded by the revision read with the profile. A profile whose CLI is not
// in the catalog is refused with validation.
func (s *Server) postCatalogModels(w http.ResponseWriter, r *http.Request) {
	rev, err := ifMatch(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var req struct{}
	if err := decodeSettings(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	name := r.PathValue("name")
	read := s.settings.Revision(settings.SectionProfiles, name)
	p, ok := s.settings.Profile(name)
	if !ok {
		writeError(w, r, api.Errorf(api.CodeNotFound, "profile %s not found", name))
		return
	}
	if rev == "" {
		rev = read
	}
	out, added, ok := agentsetup.AddMissingModels(p)
	if !ok {
		writeError(w, r, api.Errorf(api.CodeValidation, "the profile %s uses the %s CLI, which has no catalog of models", name, p.CLI))
		return
	}
	if len(added) == 0 {
		if rev != read {
			writeError(w, r, api.Errorf(api.CodeStaleSettings, "profiles/%s.yaml changed since you loaded it. Load it again to see the change.", name))
			return
		}
	} else {
		if err := s.settings.PutProfileIf(rev, out); err != nil {
			writeError(w, r, err)
			return
		}
		s.waitSettingsEvents(r.Context())
	}
	stored, ok := s.profileResponse(name)
	if !ok {
		writeError(w, r, api.Errorf(api.CodeConflict, "profile %s was removed right after it was written", name))
		return
	}
	writeJSON(w, http.StatusOK, api.CatalogModelsAdded{Added: added, Profile: stored})
}

// ---- environment check ----

// postEnvCheck expands a draft of the agent environment as the engine does
// and answers, per variable, whether it came out set, empty or failed. It
// never answers or logs a value. One check runs at a time.
func (s *Server) postEnvCheck(w http.ResponseWriter, r *http.Request) {
	var req api.AgentEnvCheck
	if err := decodeSettings(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	env := req.Env
	if env == nil {
		env = map[string]string{}
	}
	g := s.settings.General()
	g.AgentEnv = env
	if err := g.Validate(); err != nil {
		writeError(w, r, setupFieldError(err))
		return
	}
	if !s.setup.envCheck.TryLock() {
		writeError(w, r, api.Errorf(api.CodeConflict, "An environment check is already running. Try again when it has finished."))
		return
	}
	rep, ok := s.checkEnv(env)
	if !ok {
		writeError(w, r, api.Errorf(api.CodeUnavailable, "omo is shutting down"))
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// setupFieldError maps a settings validation failure to a 422 naming its
// field.
func setupFieldError(err error) error {
	var fe *settings.FieldError
	if errors.As(err, &fe) {
		e := api.Errorf(api.CodeValidation, "%s", fe.Message)
		e.Details = api.FieldDetail{Field: fe.Field}
		return e
	}
	return api.Errorf(api.CodeValidation, "%s", errorMessage(err))
}

// envChecked is the progress of one environment check.
type envChecked struct {
	mu     sync.Mutex
	states map[string]api.EnvVarCheck
}

func (c *envChecked) set(v api.EnvVarCheck) {
	c.mu.Lock()
	c.states[v.Name] = v
	c.mu.Unlock()
}

// checkEnv runs the check of env; the caller holds s.setup.envCheck, which
// is released once the check's commands have ended. It returns at the latest
// after the check limit, with every variable not checked by then failed.
// The check runs as background work of the server: Close kills its command
// and waits for it. Once Close has begun, nothing runs and ok is false.
func (s *Server) checkEnv(env map[string]string) (_ api.AgentEnvReport, ok bool) {
	timeout := s.setup.commandTimeout
	if timeout <= 0 {
		timeout = session.DefaultCommandTimeout
	}
	limit := s.setup.checkLimit
	if limit <= 0 {
		limit = envCheckLimit
	}
	progress := &envChecked{states: map[string]api.EnvVarCheck{}}
	finished := make(chan struct{})
	deadline := time.Now().Add(limit)
	started := s.background(func(ctx context.Context) {
		// The lock is let go before the answer can be written (defers run last in, first out).
		defer close(finished)
		defer s.setup.envCheck.Unlock()
		expandForCheck(ctx, env, timeout, deadline, progress)
	})
	if !started {
		s.setup.envCheck.Unlock()
		return api.AgentEnvReport{}, false
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	expired := timer.C
	if s.setup.checkExpired != nil {
		expired = s.setup.checkExpired
	}
	select {
	case <-finished:
	case <-expired:
	}
	progress.mu.Lock()
	defer progress.mu.Unlock()
	out := api.AgentEnvReport{Variables: make([]api.EnvVarCheck, 0, len(env))}
	for _, name := range slices.Sorted(maps.Keys(env)) {
		v, ok := progress.states[name]
		if !ok {
			v = api.EnvVarCheck{Name: name, State: "failed", Message: fmt.Sprintf("the check stopped after %s before this variable was checked", limit)}
		}
		out.Variables = append(out.Variables, v)
	}
	return out, true
}

// expandForCheck expands env with session.CheckEnvironmentContext, the code
// the engine uses for the agent environment, and records each variable's
// state in progress. A variable whose command timed out, or exited with a
// status other than 0 and printed nothing, is failed; the expansion is then
// repeated with that variable empty, so the others are still checked, until
// no command fails, the deadline passed or ctx ended.
// Values are only compared with "": none is kept, logged or returned.
func expandForCheck(ctx context.Context, env map[string]string, timeout time.Duration, deadline time.Time, progress *envChecked) {
	work := maps.Clone(env)
	failed := map[string]bool{}
	fail := func(name, message string) {
		failed[name] = true
		progress.set(api.EnvVarCheck{Name: name, State: "failed", Message: message})
	}
	failRest := func(message string) {
		for name := range env {
			if !failed[name] {
				fail(name, message)
			}
		}
	}
	for range len(env) + 1 {
		if time.Now().After(deadline) || ctx.Err() != nil {
			return
		}
		result, err := session.CheckEnvironmentContext(ctx, timeout, work)
		var te *session.CommandTimeoutError
		var ee *session.CommandExitError
		switch {
		case errors.As(err, &te):
			if _, ok := work[te.Variable]; !ok || failed[te.Variable] {
				failRest("it could not be checked")
				return
			}
			fail(te.Variable, fmt.Sprintf("its command did not finish within %s", timeout))
			// Empty and without its command from now on: a reference
			// to it sees an empty value.
			work[te.Variable] = ""
			continue
		case errors.As(err, &ee):
			if _, ok := work[ee.Variable]; !ok || failed[ee.Variable] {
				failRest("it could not be checked")
				return
			}
			if ee.Status < 0 {
				fail(ee.Variable, "its command was ended by a signal and printed nothing")
			} else {
				fail(ee.Variable, fmt.Sprintf("its command exited with status %d and printed nothing", ee.Status))
			}
			// Agents get the empty output; a reference to it sees that.
			work[ee.Variable] = ""
			continue
		case err != nil:
			failRest("it could not be checked")
			return
		}
		set := map[string]bool{}
		for _, entry := range result {
			name, value, _ := strings.Cut(entry, "=")
			if _, ok := env[name]; ok {
				set[name] = value != ""
			}
		}
		for name := range env {
			if failed[name] {
				continue
			}
			state := "empty"
			if set[name] {
				state = "set"
			}
			progress.set(api.EnvVarCheck{Name: name, State: state})
		}
		return
	}
	failRest("it could not be checked")
}

// ---- prompt preview ----

// postPromptPreview renders a draft of a prompt with sample data. A
// template error is an answer, not a refusal: the draft is not saved.
func (s *Server) postPromptPreview(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, _, ok := s.settings.Prompt(name); !ok || prompts.Kind(name) == "" {
		writeError(w, r, api.Errorf(api.CodeNotFound, "no prompt %q", name))
		return
	}
	var req api.PromptUpdate
	if err := decodeSettings(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	roleText := ""
	if role := prompts.RoleOf(name); role != "" {
		roleText, _, _ = s.settings.Prompt(role)
	}
	text, err := prompts.Preview(name, req.Text, roleText)
	if err == nil {
		text, err = s.previewWithSkillSets(name, req.Text, roleText, text)
	}
	if err != nil {
		writeJSON(w, http.StatusOK, api.PromptPreview{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, api.PromptPreview{Text: text})
}

// previewWithSkillSets renders the preview of a role prompt or of a role's
// instructions again with the role's skill set blocks after the
// instructions, as the engine gives them to agents. plain is the preview
// without skill sets; it is the answer when the role has no blocks and for
// message prompts.
func (s *Server) previewWithSkillSets(name, draft, roleText, plain string) (string, error) {
	var role string
	switch prompts.Kind(name) {
	case api.PromptKindRole:
		role = name
	case api.PromptKindInstructions:
		role = prompts.RoleOf(name)
	default:
		return plain, nil
	}
	blocks := s.skillSetText(role)
	if blocks == "" {
		return plain, nil
	}
	d := prompts.SampleData(role)
	if role == name {
		d.Instructions = blocks
		return prompts.RenderBounded(name, draft, d)
	}
	d.Instructions = skillsets.Join(draft, blocks)
	out, err := prompts.RenderBounded(role, roleText, d)
	if err != nil {
		return "", fmt.Errorf("the %s prompt in effect does not render: %w", role, err)
	}
	return out, nil
}

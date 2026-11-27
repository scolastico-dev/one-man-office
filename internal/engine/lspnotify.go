package engine

import (
	"fmt"
	"strings"
	"sync"

	"github.com/scolastico-dev/one-man-office/internal/agents"
	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
	"github.com/scolastico-dev/one-man-office/internal/lsp"
)

// LSPListeners are the MCP notification streams agent sessions have open.
type LSPListeners interface {
	// Notify sends text over the session's confirmed stream and reports
	// whether one took it. It is false for a session with no established
	// stream, and for one whose stream failed just now; the engine then tells
	// the agent in chat instead.
	Notify(session, text string) bool
}

// lspDelivery hands language-server reports from the runtime's debounce
// worker, which must return promptly, to a goroutine that delivers them in
// the order they arrived.
type lspDelivery struct {
	mu      sync.Mutex
	pending []lsp.Report
	wake    chan struct{}
	stop    chan struct{}
	done    chan struct{}
	unsub   func()
	// decided counts the reports whose delivery is finished: told over MCP,
	// typed, or dropped. Tests wait on it for the exact report they sent.
	decided int
}

// subscribeLSP delivers the reports of the engine's LSP runtime to the
// sessions they name. Calling it again moves the delivery to the current
// runtime (a test replaces the manager).
func (e *Engine) subscribeLSP() {
	e.stopLSPDelivery()
	d := &e.lspOut
	d.mu.Lock()
	d.pending = nil
	d.wake = make(chan struct{}, 1)
	d.stop = make(chan struct{})
	d.done = make(chan struct{})
	wake, stop, done := d.wake, d.stop, d.done
	d.mu.Unlock()
	unsub := e.lsp.Subscribe(func(r lsp.Report) {
		d.mu.Lock()
		d.pending = append(d.pending, r)
		d.mu.Unlock()
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	d.mu.Lock()
	d.unsub = unsub
	d.mu.Unlock()
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-wake:
			}
			for {
				d.mu.Lock()
				if len(d.pending) == 0 {
					d.mu.Unlock()
					break
				}
				r := d.pending[0]
				d.pending = d.pending[1:]
				d.mu.Unlock()
				e.deliverLSP(r)
				d.mu.Lock()
				d.decided++
				d.mu.Unlock()
			}
		}
	}()
}

// stopLSPDelivery ends the delivery goroutine; reports not yet delivered are
// dropped.
func (e *Engine) stopLSPDelivery() {
	d := &e.lspOut
	d.mu.Lock()
	unsub, stop, done := d.unsub, d.stop, d.done
	d.unsub, d.stop, d.done = nil, nil, nil
	d.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	if stop != nil {
		close(stop)
		<-done
	}
}

// sessionLSPDelivery is the LSP delivery setting of a live session's profile,
// as the profile is now; "" (automatic) for an unknown session or profile.
func (e *Engine) sessionLSPDelivery(id string) string {
	e.mu.Lock()
	en := e.entries[id]
	name := ""
	if en != nil {
		name = en.profile
	}
	e.mu.Unlock()
	if p, ok := e.st.Profile(name); ok {
		return p.LSPDelivery
	}
	return api.LSPDeliveryAuto
}

// deliverLSP tells each session of the report about its new issues: over its
// MCP notification stream when it has a confirmed one, and in chat otherwise.
// The profile's lsp_delivery setting wins over a stream (chat) or forbids chat (mcp). A session
// is never told twice.
func (e *Engine) deliverLSP(r lsp.Report) {
	if len(r.Issues) == 0 {
		return
	}
	manager := e.lsp
	for _, session := range r.Sessions {
		// An issue ignored after the report was queued is not told.
		render := func() string {
			own := r
			own.Issues = nil
			for _, i := range r.Issues {
				if !manager.Ignored(session, i.ID) {
					own.Issues = append(own.Issues, i)
				}
			}
			if len(own.Issues) == 0 {
				return ""
			}
			return lspText(own)
		}
		text := render()
		if text == "" {
			continue
		}
		way := e.sessionLSPDelivery(session)
		if way != api.LSPDeliveryChat && e.o.Listeners != nil && e.o.Listeners.Notify(session, text) {
			continue
		}
		if way == api.LSPDeliveryMCP {
			// Forced to MCP: the issues stay unreported until a confirmed
			// notification stream exists (a new report is made when they change).
			continue
		}
		e.deliverNotification(session, func() string { return agents.NotificationLine(render()) }, false)
	}
}

// maxLSPText leaves room for the notification prefix and the closing advice
// inside agents.MaxNotifyLength.
const maxLSPText = agents.MaxNotifyLength - 250

// lspText words a report for an agent: each issue with its file, position,
// severity, message and the id `omo ai lsp ignore` takes. Messages come from
// a language server, so they are only ever data inside this sentence.
func lspText(r lsp.Report) string {
	var b strings.Builder
	n := len(r.Issues)
	fmt.Fprintf(&b, "Language server: %d new issue", n)
	if n != 1 {
		b.WriteByte('s')
	}
	fmt.Fprintf(&b, " in %s:", tailRunes(r.Worktree, 80))
	shown := 0
	for _, i := range r.Issues {
		// File and message are cut so the id and the advice always fit
		// inside one notification line.
		item := fmt.Sprintf(" %s:%d:%d %s: %s (id %s);", tailRunes(i.File, 100), i.Range.Start.Line+1, i.Range.Start.Character+1,
			severityName(i.Severity), headRunes(strings.TrimSpace(i.Message), maxLSPMessage), i.ID)
		if shown > 0 && b.Len()+len(item) > maxLSPText {
			break
		}
		b.WriteString(item)
		shown++
	}
	if shown < n {
		fmt.Fprintf(&b, " and %d more (they are reported again when they change).", n-shown)
	}
	b.WriteString(" Fix them, or silence a wrong report with `omo ai lsp ignore <id>` (MCP tool lsp_ignore).")
	return b.String()
}

// maxLSPMessage caps one issue's message in a notification.
const maxLSPMessage = 160

func headRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func tailRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return "…" + string(r[len(r)-n+1:])
	}
	return s
}

func severityName(s int) string {
	switch s {
	case 1:
		return "error"
	case 2:
		return "warning"
	case 3:
		return "information"
	case 4:
		return "hint"
	}
	return "issue"
}

// IgnoreLSPIssue suppresses the issue id in the worktrees of the caller's
// own session: it is no longer reported there, queued or in the future. Only
// the working roles have a monitored worktree; an id that names no issue of
// the caller's worktrees is not found, whatever other sessions see.
func (e *Engine) IgnoreLSPIssue(a board.Actor, id string) (api.LSPIgnoreResult, error) {
	switch {
	case a.Session == "" || a.Purpose != api.PurposeWork:
		return api.LSPIgnoreResult{}, api.Errorf(api.CodeForbidden, "only a working agent session has monitored worktrees to ignore issues in")
	case a.Role != api.RolePM && a.Role != api.RoleDeveloper && a.Role != api.RoleReviewer:
		return api.LSPIgnoreResult{}, api.Errorf(api.CodeForbidden, "the %s has no monitored worktree", a.Role)
	case strings.TrimSpace(id) == "":
		return api.LSPIgnoreResult{}, api.Errorf(api.CodeBadRequest, "the issue id is empty")
	}
	var found *lsp.Issue
	for _, i := range e.lsp.Snapshot(a.Session) {
		if i.ID == id {
			found = &i
			break
		}
	}
	if found == nil || !e.lsp.Ignore(a.Session, id) {
		return api.LSPIgnoreResult{}, api.Errorf(api.CodeNotFound, "no language-server issue %q in your worktree", id)
	}
	return api.LSPIgnoreResult{ID: id, Ignored: true, Worktree: found.Worktree, File: found.File,
		Line: found.Range.Start.Line + 1, Column: found.Range.Start.Character + 1, Message: found.Message}, nil
}

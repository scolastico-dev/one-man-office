package server

import (
	"context"
	"encoding/base64"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
)

const (
	deviceTermBuffer     = 256 * 1024 // unread output kept per session
	deviceTermReadMax    = 64 * 1024  // output returned by one read
	deviceTermSendMax    = 64 * 1024  // text of one send
	deviceTermChunk      = 32 * 1024  // raw bytes in one terminal_input message
	deviceTermMaxTotal   = 128
	deviceTermMaxPerUser = 8
	deviceTermReadWait   = 2 * time.Minute
	deviceExecDefault    = time.Minute
	deviceExecMax        = time.Hour
	deviceTermCwdMax     = 4096
	deviceTermCommandMax = 64 * 1024
)

// deviceTerm is one terminal session on a UI computer. The UI is the authority:
// a session runs only once the UI answered terminal_opened. All fields are
// guarded by the registry lock.
type deviceTerm struct {
	id         string
	owner      string // agent session id, or "user"
	deviceID   string
	deviceName string
	cwd        string
	exec       bool
	state      string // opening, running, ended
	buf        []byte
	dropped    int
	exitCode   *int
	endReason  string
	openErr    string
	opened     chan struct{}
	changed    chan struct{}
}

func (t *deviceTerm) broadcast() {
	close(t.changed)
	t.changed = make(chan struct{})
}

// endLocked ends a session once; the registry lock must be held.
func (t *deviceTerm) endLocked(reason string, code *int) {
	if t.state == "ended" {
		return
	}
	if t.state == "opening" {
		close(t.opened)
	}
	t.state, t.exitCode, t.endReason = "ended", code, reason
	t.broadcast()
}

func (t *deviceTerm) appendLocked(b []byte) {
	t.buf = append(t.buf, b...)
	if over := len(t.buf) - deviceTermBuffer; over > 0 {
		t.buf = append([]byte(nil), t.buf[over:]...)
		t.dropped += over
	}
	t.broadcast()
}

func deviceOwner(actor board.Actor) string {
	if actor.Role == api.RoleUser || actor.Session == "" {
		return "user"
	}
	return actor.Session
}

// terminalForLocked finds a session the caller may use. Another agent session's
// session is reported as not found, so ids leak nothing.
func (s *Server) terminalForLocked(actor board.Actor, id string) (*deviceTerm, error) {
	t := s.devices.terms[id]
	if t == nil || actor.Role != api.RoleUser && t.owner != deviceOwner(actor) {
		return nil, api.Errorf(api.CodeNotFound, "terminal session does not exist or belongs to another agent session")
	}
	return t, nil
}

// endDeviceTerminalsLocked ends every session of device d, telling the UI
// when tell is set (a closing channel cannot be told).
func (s *Server) endDeviceTerminalsLocked(d *uiDevice, reason string, tell bool) {
	for _, t := range s.devices.terms {
		if t.deviceID == d.id && t.state != "ended" {
			if tell {
				s.sendDeviceTerminate(d, t.id)
			}
			t.endLocked(reason, nil)
		}
	}
}

// sendDeviceTerminate queues a terminal_close without blocking. When the control
// queue is full the message cannot be delivered, so the channel is ended: the UI
// must end all its sessions when the channel closes, and a live remote shell is
// never forgotten silently. The registry lock may be held.
func (s *Server) sendDeviceTerminate(d *uiDevice, id string) {
	select {
	case d.out <- api.UIDeviceMessage{Type: "terminal_close", ID: id}:
	default:
		d.cancel()
	}
}

// selectTerminalDevice picks the device for a terminal request. Nothing is sent
// to a device whose terminal is off.
func (s *Server) selectTerminalDevice(name string) (*uiDevice, error) {
	var on, all []string
	var choice []*uiDevice
	for _, d := range s.devices.devices {
		if d.settings.Name == "" {
			continue
		}
		all = append(all, d.settings.Name)
		if name != "" && d.settings.Name == name {
			if !d.settings.Terminal {
				return nil, api.Errorf(api.CodeForbidden, "the terminal is off on device %q; only the user can turn it on in the omo ui", name)
			}
			return d, nil
		}
		if d.settings.Terminal {
			on = append(on, d.settings.Name)
			choice = append(choice, d)
		}
	}
	sort.Strings(all)
	sort.Strings(on)
	switch {
	case name != "":
		return nil, api.Errorf(api.CodeConflict, "no connected device named %q; connected devices: %s", name, strings.Join(all, ", "))
	case len(all) == 0:
		return nil, api.Errorf(api.CodeConflict, "no omo ui device is connected")
	case len(choice) == 0:
		return nil, api.Errorf(api.CodeForbidden, "the terminal is off on every connected device (%s); only the user can turn it on in the omo ui", strings.Join(all, ", "))
	case len(choice) > 1:
		return nil, api.Errorf(api.CodeConflict, "select a device with --device; devices with the terminal on: %s", strings.Join(on, ", "))
	}
	return choice[0], nil
}

// startDeviceTerminal registers a session, asks the UI to start it and waits for
// the UI's answer.
func (s *Server) startDeviceTerminal(ctx context.Context, actor board.Actor, device, cwd, command string, cols, rows int, exec bool) (*deviceTerm, error) {
	if len(cwd) > deviceTermCwdMax || strings.ContainsRune(cwd, 0) {
		return nil, api.Errorf(api.CodeValidation, "cwd must be at most %d bytes without NUL", deviceTermCwdMax)
	}
	if cols == 0 {
		cols = 120
	}
	if rows == 0 {
		rows = 30
	}
	if cols < 1 || cols > 1000 || rows < 1 || rows > 1000 {
		return nil, api.Errorf(api.CodeValidation, "cols and rows must be 1 to 1000")
	}
	s.devices.mu.Lock()
	d, err := s.selectTerminalDevice(device)
	if err != nil {
		s.devices.mu.Unlock()
		return nil, err
	}
	owner, mine := deviceOwner(actor), 0
	total := 0
	for _, t := range s.devices.terms {
		// An ended session that was not closed yet holds no shell.
		if t.state == "ended" {
			continue
		}
		total++
		if t.owner == owner {
			mine++
		}
	}
	if total >= deviceTermMaxTotal || mine >= deviceTermMaxPerUser {
		s.devices.mu.Unlock()
		return nil, api.Errorf(api.CodeUnavailable, "too many terminal sessions; close one you no longer need")
	}
	t := &deviceTerm{id: uuid.NewString(), owner: owner, deviceID: d.id, deviceName: d.settings.Name, cwd: cwd, exec: exec,
		state: "opening", opened: make(chan struct{}), changed: make(chan struct{})}
	// Admission and the request to the UI happen under one lock hold, so every
	// revocation (setting off, closed channel, ended agent session) either
	// comes before the check above or finds this session and queues its
	// terminal_close behind the terminal_open.
	m := api.UIDeviceMessage{Type: "terminal_open", ID: t.id, Cwd: cwd, Cols: cols, Rows: rows, Command: command}
	select {
	case d.out <- m:
	default:
		s.devices.mu.Unlock()
		return nil, api.Errorf(api.CodeUnavailable, "device is busy; try again")
	}
	s.devices.terms[t.id] = t
	s.devices.mu.Unlock()
	// The agent session may have ended while this request was on its way; the
	// reaper closes the session in that case.
	s.wakeDeviceTerminals()
	fail := func(err error) (*deviceTerm, error) {
		s.devices.mu.Lock()
		if t.state != "ended" {
			s.sendDeviceTerminate(d, t.id)
			t.endLocked("open failed", nil)
		}
		delete(s.devices.terms, t.id)
		s.devices.mu.Unlock()
		return nil, err
	}
	wait, cancel := context.WithTimeout(ctx, deviceConnectTimeout)
	defer cancel()
	select {
	case <-t.opened:
	case <-wait.Done():
		return fail(api.Errorf(api.CodeUnavailable, "device did not answer the terminal request in time"))
	}
	s.devices.mu.Lock()
	openErr, reason := t.openErr, t.endReason
	s.devices.mu.Unlock()
	if openErr != "" {
		return fail(api.Errorf(api.CodeUnavailable, "device refused the terminal: %s", openErr))
	}
	if reason != "" && !exec {
		return fail(api.Errorf(api.CodeUnavailable, "terminal ended while opening: %s", reason))
	}
	return t, nil
}

func (s *Server) postDeviceTerminalOpen(w http.ResponseWriter, r *http.Request) {
	var in api.UIDeviceTerminalOpen
	if err := decode(w, r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	t, err := s.startDeviceTerminal(r.Context(), actorFrom(r), in.Device, in.Cwd, "", in.Cols, in.Rows, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.devices.mu.Lock()
	out := t.wire()
	s.devices.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (t *deviceTerm) wire() api.UIDeviceTerminal {
	return api.UIDeviceTerminal{ID: t.id, Device: t.deviceName, Cwd: t.cwd, State: t.state, ExitCode: t.exitCode, EndNote: t.endReason, Unread: t.readableLocked()}
}

func (s *Server) listDeviceTerminals(w http.ResponseWriter, r *http.Request) {
	actor := actorFrom(r)
	out := api.UIDeviceTerminalList{Terminals: []api.UIDeviceTerminal{}}
	s.devices.mu.Lock()
	for _, t := range s.devices.terms {
		if !t.exec && t.state != "opening" && (actor.Role == api.RoleUser || t.owner == deviceOwner(actor)) {
			out.Terminals = append(out.Terminals, t.wire())
		}
	}
	s.devices.mu.Unlock()
	sort.Slice(out.Terminals, func(i, j int) bool { return out.Terminals[i].ID < out.Terminals[j].ID })
	writeJSON(w, http.StatusOK, out)
}

var deviceKeys = map[string]string{
	"enter": "\r", "tab": "\t", "esc": "\x1b", "escape": "\x1b", "backspace": "\x7f", "space": " ",
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D",
	"home": "\x1b[H", "end": "\x1b[F", "delete": "\x1b[3~", "pageup": "\x1b[5~", "pagedown": "\x1b[6~",
}

// deviceKeyBytes maps a key name (enter, tab, esc, backspace, space, arrows,
// home, end, delete, pageup, pagedown, ctrl-a to ctrl-z) to what a terminal
// sends for it.
func deviceKeyBytes(name string) (string, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if v, ok := deviceKeys[name]; ok {
		return v, true
	}
	if len(name) == 6 && strings.HasPrefix(name, "ctrl-") && name[5] >= 'a' && name[5] <= 'z' {
		return string(rune(name[5]-'a') + 1), true
	}
	return "", false
}

func (s *Server) postDeviceTerminalSend(w http.ResponseWriter, r *http.Request) {
	var in api.UIDeviceTerminalSend
	if err := decode(w, r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	data := in.Text
	for _, k := range in.Keys {
		b, ok := deviceKeyBytes(k)
		if !ok {
			writeError(w, r, api.Errorf(api.CodeValidation, "unknown key %q; use enter, tab, esc, backspace, space, up, down, left, right, home, end, delete, pageup, pagedown or ctrl-a to ctrl-z", k))
			return
		}
		data += b
	}
	if data == "" || len(data) > deviceTermSendMax {
		writeError(w, r, api.Errorf(api.CodeValidation, "send needs text or keys, at most %d bytes", deviceTermSendMax))
		return
	}
	s.devices.mu.Lock()
	t, err := s.terminalForLocked(actorFrom(r), in.ID)
	var d *uiDevice
	if err == nil {
		if t.state != "running" {
			err = api.Errorf(api.CodeConflict, "terminal session has ended: %s", t.endReason)
		} else if d = s.devices.devices[t.deviceID]; d == nil {
			err = api.Errorf(api.CodeConflict, "terminal session has ended: device disconnected")
		}
	}
	s.devices.mu.Unlock()
	if err != nil {
		writeError(w, r, err)
		return
	}
	wait, cancel := context.WithTimeout(r.Context(), deviceConnectTimeout)
	defer cancel()
	for raw := []byte(data); len(raw) > 0; {
		n := min(len(raw), deviceTermChunk)
		m := api.UIDeviceMessage{Type: "terminal_input", ID: t.id, Data: base64.StdEncoding.EncodeToString(raw[:n])}
		select {
		case d.out <- m:
		case <-wait.Done():
			writeError(w, r, api.Errorf(api.CodeUnavailable, "device did not take the input"))
			return
		case <-d.ctx.Done():
			writeError(w, r, api.Errorf(api.CodeUnavailable, "device disconnected"))
			return
		}
		raw = raw[n:]
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) postDeviceTerminalRead(w http.ResponseWriter, r *http.Request) {
	var in api.UIDeviceTerminalRead
	if err := decode(w, r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	wait := time.Duration(in.WaitMS) * time.Millisecond
	if in.WaitMS < 0 || wait > deviceTermReadWait {
		writeError(w, r, api.Errorf(api.CodeValidation, "wait must be 0 to %d milliseconds", deviceTermReadWait.Milliseconds()))
		return
	}
	waitCtx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	for {
		s.devices.mu.Lock()
		t, err := s.terminalForLocked(actorFrom(r), in.ID)
		if err != nil {
			s.devices.mu.Unlock()
			writeError(w, r, err)
			return
		}
		if t.readableLocked() > 0 || t.state == "ended" || waitCtx.Err() != nil {
			out := t.takeLocked()
			s.devices.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		changed := t.changed
		s.devices.mu.Unlock()
		select {
		case <-changed:
		case <-waitCtx.Done():
		}
	}
}

// completeUTF8 returns the length of the longest prefix of b that does not end
// in the start of a multi-byte character whose rest has not arrived yet.
func completeUTF8(b []byte) int {
	for i := 1; i <= 3 && i <= len(b); i++ {
		c := b[len(b)-i]
		if utf8.RuneStart(c) {
			need := 1
			switch {
			case c >= 0xF0 && c <= 0xF4:
				need = 4
			case c >= 0xE0 && c < 0xF0:
				need = 3
			case c >= 0xC2 && c < 0xE0:
				need = 2
			}
			if need > i {
				return len(b) - i
			}
			return len(b)
		}
	}
	return len(b)
}

// readableLocked is how much of the buffer a read may take: a character split
// across two device messages waits for its rest until the session ended.
func (t *deviceTerm) readableLocked() int {
	if t.state == "ended" {
		return len(t.buf)
	}
	return completeUTF8(t.buf)
}

// takeLocked removes the next chunk of unread output.
func (t *deviceTerm) takeLocked() api.UIDeviceTerminalOutput {
	avail := t.readableLocked()
	n := min(avail, deviceTermReadMax)
	if n < avail {
		// Cut by size: do not split a character, but always make progress.
		if c := completeUTF8(t.buf[:n]); c > 0 {
			n = c
		}
	}
	out := api.UIDeviceTerminalOutput{Output: strings.ToValidUTF8(string(t.buf[:n]), "\ufffd"), Dropped: t.dropped}
	t.buf = append([]byte(nil), t.buf[n:]...)
	t.dropped = 0
	out.More = t.readableLocked() > 0
	if t.state == "ended" && len(t.buf) == 0 {
		out.Ended, out.ExitCode, out.EndNote = true, t.exitCode, t.endReason
	}
	return out
}

func (s *Server) postDeviceTerminalClose(w http.ResponseWriter, r *http.Request) {
	var in api.UIDeviceTerminalClose
	if err := decode(w, r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	s.devices.mu.Lock()
	t, err := s.terminalForLocked(actorFrom(r), in.ID)
	if err == nil {
		s.closeTerminalLocked(t, "closed by caller")
	}
	s.devices.mu.Unlock()
	reply(w, r, http.StatusOK, map[string]any{}, err)
}

// closeTerminalLocked ends a session, tells the UI and forgets it.
func (s *Server) closeTerminalLocked(t *deviceTerm, reason string) {
	if t.state != "ended" {
		if d := s.devices.devices[t.deviceID]; d != nil {
			s.sendDeviceTerminate(d, t.id)
		}
		t.endLocked(reason, nil)
	}
	delete(s.devices.terms, t.id)
}

func (s *Server) postDeviceExec(w http.ResponseWriter, r *http.Request) {
	var in api.UIDeviceExec
	if err := decode(w, r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	timeout := time.Duration(in.TimeoutMS) * time.Millisecond
	if in.TimeoutMS == 0 {
		timeout = deviceExecDefault
	}
	if in.TimeoutMS < 0 || timeout > deviceExecMax {
		writeError(w, r, api.Errorf(api.CodeValidation, "timeout must be up to %d milliseconds", deviceExecMax.Milliseconds()))
		return
	}
	if strings.TrimSpace(in.Command) == "" || len(in.Command) > deviceTermCommandMax || strings.ContainsRune(in.Command, 0) {
		writeError(w, r, api.Errorf(api.CodeValidation, "command must be 1 to %d bytes without NUL", deviceTermCommandMax))
		return
	}
	t, err := s.startDeviceTerminal(r.Context(), actorFrom(r), in.Device, in.Cwd, in.Command, 0, 0, true)
	if err != nil {
		writeError(w, r, err)
		return
	}
	wait, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	for {
		s.devices.mu.Lock()
		if t.state == "ended" || wait.Err() != nil {
			break
		}
		changed := t.changed
		s.devices.mu.Unlock()
		select {
		case <-changed:
		case <-wait.Done():
		}
	}
	out := api.UIDeviceExecResult{Truncated: t.dropped > 0, Output: strings.ToValidUTF8(string(t.buf), "�")}
	if t.state == "ended" {
		out.ExitCode, out.EndNote = t.exitCode, t.endReason
	} else {
		out.TimedOut = true
		out.EndNote = "timed out"
	}
	s.closeTerminalLocked(t, out.EndNote)
	s.devices.mu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDeviceTerminalMessage applies a terminal_* message of device d. Unknown
// or foreign session ids are ignored: output and exit may trail a close.
func (s *Server) handleDeviceTerminalMessage(d *uiDevice, m api.UIDeviceMessage) (api.UIDeviceMessage, bool) {
	var data []byte
	if m.Type == "terminal_output" {
		var err error
		if data, err = base64.StdEncoding.DecodeString(m.Data); err != nil {
			return api.UIDeviceMessage{Type: "error", ID: m.ID, Code: string(api.CodeBadRequest), Reason: "terminal_output data must be base64"}, true
		}
	}
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	t := s.devices.terms[m.ID]
	if t == nil || t.deviceID != d.id || t.state == "ended" {
		return api.UIDeviceMessage{}, false
	}
	switch m.Type {
	case "terminal_opened":
		if t.state == "opening" {
			t.state = "running"
			close(t.opened)
			t.broadcast()
		}
	case "terminal_refused":
		if t.state == "opening" {
			t.openErr = m.Reason
			if t.openErr == "" {
				t.openErr = "refused by UI"
			}
			t.endLocked("refused by UI", nil)
		}
	case "terminal_output":
		t.appendLocked(data)
	case "terminal_exit":
		reason := m.Reason
		if reason == "" {
			reason = "exited"
		}
		t.endLocked(reason, m.ExitCode)
	}
	return api.UIDeviceMessage{}, false
}

// wakeDeviceTerminals asks the reaper to look for ended agent sessions.
func (s *Server) wakeDeviceTerminals() {
	select {
	case s.devices.wake <- struct{}{}:
	default:
	}
}

// runDeviceTerminalReaper closes the terminal sessions and the forwards of
// agent sessions that have ended, however they ended, until ctx ends.
func (s *Server) runDeviceTerminalReaper(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.devices.wake:
		}
		s.devices.mu.Lock()
		owners := map[string]bool{}
		for _, t := range s.devices.terms {
			if t.owner != "user" {
				owners[t.owner] = true
			}
		}
		for _, d := range s.devices.devices {
			for _, f := range d.forwards {
				if !f.named && f.owner != "" && f.owner != "user" {
					owners[f.owner] = true
				}
			}
		}
		s.devices.mu.Unlock()
		if len(owners) == 0 {
			continue
		}
		live, err := s.board.AgentSessions(ctx, board.User, true)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Printf("device terminals: list the live agent sessions: %v", err)
			}
			continue
		}
		for _, sess := range live {
			if sess.State != api.SessionEnded {
				delete(owners, sess.ID)
			}
		}
		s.devices.mu.Lock()
		for _, t := range s.devices.terms {
			if owners[t.owner] {
				s.closeTerminalLocked(t, "agent session ended")
			}
		}
		for _, d := range s.devices.devices {
			for t, f := range d.forwards {
				if !f.named && owners[f.owner] {
					f.close()
					delete(d.forwards, t)
				}
			}
		}
		s.devices.mu.Unlock()
	}
}

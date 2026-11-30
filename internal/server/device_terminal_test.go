package server

import (
	"context"
	"encoding/base64"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket/wsjson"
	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
)

// termDevice is a scripted stand-in for a UI computer's shell. Its goroutine
// owns the websocket reads: terminal_open is answered with terminal_opened
// (cwd "refuse" is refused, "hang" is never answered); a command starting with "sleep" never exits and
// any other command prints "ran:<command>" and exits with code 3; typed input
// is echoed as "out:<line>" per Enter, and the line "exit" ends the session.
type termDevice struct {
	*fakeUIDevice
	opens   atomic.Int32
	closes  chan string
	seq     chan string // "open:<id>" and "close:<id>" in the order they arrived
	control chan deviceTestMessage
}

type termWire struct {
	Type     string `json:"type"`
	ID       string `json:"id,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	Command  string `json:"command,omitempty"`
	Data     string `json:"data,omitempty"`
	Reason   string `json:"reason,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
}

func newTermDevice(t *testing.T, s *Server, b *browser, name string, terminal bool) *termDevice {
	t.Helper()
	f := newFakeUIDevice(t, s, b, name, "off")
	d := &termDevice{fakeUIDevice: f, closes: make(chan string, 16), seq: make(chan string, 64), control: make(chan deviceTestMessage, 16)}
	if terminal {
		d.setTerminal(true)
	}
	go d.serve()
	return d
}

// setTerminal announces the terminal setting before serve runs.
func (d *termDevice) setTerminal(on bool) {
	d.send(deviceTestMessage{Type: "announce", Name: d.info.Name, PortMode: "off", Terminal: on})
	if m := d.read(); m.Type != "announced" {
		d.t.Fatalf("announce: %+v", m)
	}
}

// announceTerminal changes the setting while serve runs and waits for the answer.
func (d *termDevice) announceTerminal(on bool) {
	d.send(deviceTestMessage{Type: "announce", Name: d.info.Name, PortMode: "off", Terminal: on})
	if m := <-d.control; m.Type != "announced" {
		d.t.Fatalf("announce: %+v", m)
	}
}

func (d *termDevice) write(m termWire) {
	_ = wsjson.Write(context.Background(), d.ws, m)
}

func (d *termDevice) serve() {
	lines := map[string]string{}
	for {
		var raw map[string]any
		if err := wsjson.Read(context.Background(), d.ws, &raw); err != nil {
			return
		}
		kind, _ := raw["type"].(string)
		id, _ := raw["id"].(string)
		switch kind {
		case "terminal_open":
			d.opens.Add(1)
			d.seq <- "open:" + id
			cwd, _ := raw["cwd"].(string)
			if cwd == "hang" {
				continue
			}
			command, _ := raw["command"].(string)
			if cwd == "refuse" {
				d.write(termWire{Type: "terminal_refused", ID: id, Reason: "no such folder"})
				continue
			}
			d.write(termWire{Type: "terminal_opened", ID: id})
			if command != "" && !strings.HasPrefix(command, "sleep") {
				d.write(termWire{Type: "terminal_output", ID: id, Data: base64.StdEncoding.EncodeToString([]byte("ran:" + command + "\r\n"))})
				three := 3
				d.write(termWire{Type: "terminal_exit", ID: id, ExitCode: &three})
			}
		case "terminal_input":
			data, _ := raw["data"].(string)
			in, _ := base64.StdEncoding.DecodeString(data)
			for _, c := range string(in) {
				if c != '\r' {
					lines[id] += string(c)
					continue
				}
				line := lines[id]
				lines[id] = ""
				if line == "exit" {
					zero := 0
					d.write(termWire{Type: "terminal_exit", ID: id, ExitCode: &zero})
					continue
				}
				d.write(termWire{Type: "terminal_output", ID: id, Data: base64.StdEncoding.EncodeToString([]byte("out:" + line + "\r\n"))})
			}
		case "terminal_close":
			d.seq <- "close:" + id
			d.closes <- id
		default:
			var m deviceTestMessage
			m.Type = kind
			d.control <- m
		}
	}
}

func termCall[T any](t *testing.T, c *caller, want int, path string, body any) T {
	t.Helper()
	method := "POST"
	if body == nil {
		method = "GET"
	}
	return okJSON[T](t, c, want, method, path, body)
}

// readUntilEnded collects output until the session reports its end.
func readUntilEnded(t *testing.T, c *caller, id string) (string, api.UIDeviceTerminalOutput) {
	t.Helper()
	var all strings.Builder
	for {
		out := termCall[api.UIDeviceTerminalOutput](t, c, 200, "/api/devices/terminal/read", api.UIDeviceTerminalRead{ID: id, WaitMS: 120000})
		all.WriteString(out.Output)
		if out.Ended {
			return all.String(), out
		}
	}
}

func TestDeviceTerminalSessionAndExec(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	a := s.agent(t, session.ID)
	d := newTermDevice(t, s, b, "laptop", true)
	if !termCall[api.UIDeviceList](t, a, 200, "/api/devices", nil).Devices[0].Terminal {
		t.Fatal("terminal flag not listed")
	}
	// A refusal by the UI is an error and leaves no session.
	a.fails(503, api.CodeUnavailable, "POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{Cwd: "refuse"})
	if n := len(termCall[api.UIDeviceTerminalList](t, a, 200, "/api/devices/terminal", nil).Terminals); n != 0 {
		t.Fatalf("%d sessions after a refusal", n)
	}
	open := termCall[api.UIDeviceTerminal](t, a, 200, "/api/devices/terminal/open", api.UIDeviceTerminalOpen{Cwd: "/work"})
	if open.ID == "" || open.Device != "laptop" || open.Cwd != "/work" {
		t.Fatalf("%+v", open)
	}
	termCall[map[string]any](t, a, 200, "/api/devices/terminal/send", api.UIDeviceTerminalSend{ID: open.ID, Text: "echo hi", Keys: []string{"enter"}})
	got := termCall[api.UIDeviceTerminalOutput](t, a, 200, "/api/devices/terminal/read", api.UIDeviceTerminalRead{ID: open.ID, WaitMS: 120000})
	if got.Output != "out:echo hi\r\n" || got.Ended {
		t.Fatalf("%+v", got)
	}
	list := termCall[api.UIDeviceTerminalList](t, a, 200, "/api/devices/terminal", nil)
	if len(list.Terminals) != 1 || list.Terminals[0].State != "running" {
		t.Fatalf("%+v", list)
	}
	a.fails(422, api.CodeValidation, "POST", "/api/devices/terminal/send", api.UIDeviceTerminalSend{ID: open.ID, Keys: []string{"hyper"}})
	// The shell ends: the read reports the exit code after the last output.
	termCall[map[string]any](t, a, 200, "/api/devices/terminal/send", api.UIDeviceTerminalSend{ID: open.ID, Text: "exit", Keys: []string{"enter"}})
	_, end := readUntilEnded(t, a, open.ID)
	if end.ExitCode == nil || *end.ExitCode != 0 {
		t.Fatalf("%+v", end)
	}
	a.fails(409, api.CodeConflict, "POST", "/api/devices/terminal/send", api.UIDeviceTerminalSend{ID: open.ID, Text: "x"})
	termCall[map[string]any](t, a, 200, "/api/devices/terminal/close", api.UIDeviceTerminalClose{ID: open.ID})
	a.fails(404, api.CodeNotFound, "POST", "/api/devices/terminal/read", api.UIDeviceTerminalRead{ID: open.ID})
	// A live session is told to end when it is closed.
	open = termCall[api.UIDeviceTerminal](t, a, 200, "/api/devices/terminal/open", api.UIDeviceTerminalOpen{})
	termCall[map[string]any](t, a, 200, "/api/devices/terminal/close", api.UIDeviceTerminalClose{ID: open.ID})
	if id := <-d.closes; id != open.ID {
		t.Fatalf("closed %s, want %s", id, open.ID)
	}
	// exec returns output and the exit code; it is no listed session.
	ex := termCall[api.UIDeviceExecResult](t, a, 200, "/api/devices/exec", api.UIDeviceExec{Command: "make test", Cwd: "/work"})
	if ex.Output != "ran:make test\r\n" || ex.ExitCode == nil || *ex.ExitCode != 3 || ex.TimedOut {
		t.Fatalf("%+v", ex)
	}
	// The timeout ends a command that does not finish; the UI is told.
	ex = termCall[api.UIDeviceExecResult](t, a, 200, "/api/devices/exec", api.UIDeviceExec{Command: "sleep 1000", TimeoutMS: 1})
	if !ex.TimedOut || ex.ExitCode != nil {
		t.Fatalf("%+v", ex)
	}
	<-d.closes
	if n := len(termCall[api.UIDeviceTerminalList](t, a, 200, "/api/devices/terminal", nil).Terminals); n != 0 {
		t.Fatalf("%d sessions left", n)
	}
}

func TestDeviceTerminalOffSendsNothing(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	a := s.agent(t, liveSession(t, s, api.RoleDeveloper).ID)
	d := newTermDevice(t, s, b, "laptop", false)
	a.fails(403, api.CodeForbidden, "POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{})
	a.fails(403, api.CodeForbidden, "POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{Device: "laptop"})
	a.fails(403, api.CodeForbidden, "POST", "/api/devices/exec", api.UIDeviceExec{Device: "laptop", Command: "ls"})
	// Messages reach the device in order, so the answer to this one proves
	// that no terminal request was queued before it.
	d.announceTerminal(false)
	if n := d.opens.Load(); n != 0 {
		t.Fatalf("%d terminal requests reached the device", n)
	}
	a.fails(403, api.CodeForbidden, "GET", "/api/ui/device", nil)
	a.fails(409, api.CodeConflict, "POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{Device: "gone"})
}

func TestDeviceTerminalEndsWithSettingAndChannel(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	a := s.agent(t, liveSession(t, s, api.RoleDeveloper).ID)
	d := newTermDevice(t, s, b, "laptop", true)
	one := termCall[api.UIDeviceTerminal](t, a, 200, "/api/devices/terminal/open", api.UIDeviceTerminalOpen{})
	d.announceTerminal(false)
	if id := <-d.closes; id != one.ID {
		t.Fatalf("closed %s, want %s", id, one.ID)
	}
	_, end := readUntilEnded(t, a, one.ID)
	if end.EndNote != "terminal turned off" || end.ExitCode != nil {
		t.Fatalf("%+v", end)
	}
	a.fails(403, api.CodeForbidden, "POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{})
	d.announceTerminal(true)
	two := termCall[api.UIDeviceTerminal](t, a, 200, "/api/devices/terminal/open", api.UIDeviceTerminalOpen{})
	s.devices.mu.Lock()
	gone := s.devices.devices[d.info.ID].done
	s.devices.mu.Unlock()
	d.ws.CloseNow()
	<-gone
	_, end = readUntilEnded(t, a, two.ID)
	if end.EndNote != "device disconnected" {
		t.Fatalf("%+v", end)
	}
}

func TestDeviceTerminalBelongsToItsAgentSession(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	first := liveSession(t, s, api.RoleDeveloper)
	a := s.agent(t, first.ID)
	other := s.agent(t, liveSession(t, s, api.RoleReviewer).ID)
	d := newTermDevice(t, s, b, "laptop", true)
	one := termCall[api.UIDeviceTerminal](t, a, 200, "/api/devices/terminal/open", api.UIDeviceTerminalOpen{})
	other.fails(404, api.CodeNotFound, "POST", "/api/devices/terminal/send", api.UIDeviceTerminalSend{ID: one.ID, Text: "x"})
	other.fails(404, api.CodeNotFound, "POST", "/api/devices/terminal/read", api.UIDeviceTerminalRead{ID: one.ID})
	other.fails(404, api.CodeNotFound, "POST", "/api/devices/terminal/close", api.UIDeviceTerminalClose{ID: one.ID})
	if n := len(termCall[api.UIDeviceTerminalList](t, other, 200, "/api/devices/terminal", nil).Terminals); n != 0 {
		t.Fatalf("another session lists %d sessions", n)
	}
	// The session ends with its agent session.
	if err := s.board.EndSession(context.Background(), first.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if id := <-d.closes; id != one.ID {
		t.Fatalf("closed %s, want %s", id, one.ID)
	}
	s.devices.mu.Lock()
	_, left := s.devices.terms[one.ID]
	s.devices.mu.Unlock()
	if left {
		t.Fatal("session outlived its agent session")
	}
}

func TestDeviceTerminalOutputIsBounded(t *testing.T) {
	tm := &deviceTerm{state: "running", changed: make(chan struct{})}
	tm.appendLocked([]byte(strings.Repeat("a", deviceTermBuffer)))
	tm.appendLocked([]byte(strings.Repeat("b", 10)))
	if len(tm.buf) != deviceTermBuffer || tm.dropped != 10 {
		t.Fatalf("buffer %d dropped %d", len(tm.buf), tm.dropped)
	}
	out := tm.takeLocked()
	if len(out.Output) != deviceTermReadMax || !out.More || out.Dropped != 10 {
		t.Fatalf("read %d more %v dropped %d", len(out.Output), out.More, out.Dropped)
	}
}

func TestDeviceTerminateNeverDroppedSilently(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &uiDevice{ctx: ctx, cancel: cancel, out: make(chan api.UIDeviceMessage, 1)}
	s := &Server{}
	s.sendDeviceTerminate(d, "one")
	if ctx.Err() != nil || len(d.out) != 1 {
		t.Fatal("a close that fits must be queued and keep the channel")
	}
	// The queue is full now: the close cannot be delivered, so the channel ends
	// and the UI ends its sessions with it.
	s.sendDeviceTerminate(d, "two")
	if ctx.Err() == nil {
		t.Fatal("a close that could not be queued left the channel and the remote shell alive")
	}
}

// An open that is still on its way when its agent session ends must not leave a
// shell behind: the UI gets the close after the open.
func TestDeviceTerminalOpenAfterAgentSessionEnded(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	sess := liveSession(t, s, api.RoleDeveloper)
	d := newTermDevice(t, s, b, "laptop", true)
	if err := s.board.EndSession(context.Background(), sess.ID, "test"); err != nil {
		t.Fatal(err)
	}
	// Whether the open itself fails or the session is closed right after it
	// opened depends on the order of the UI's answer and the reaper; either way
	// the UI must see the close after the open and nothing must be left.
	_, _ = s.startDeviceTerminal(context.Background(), board.Actor{Role: api.RoleDeveloper, Session: sess.ID}, "", "", "", 0, 0, false)
	first, second := <-d.seq, <-d.seq
	if !strings.HasPrefix(first, "open:") || second != "close:"+strings.TrimPrefix(first, "open:") {
		t.Fatalf("the UI saw %q then %q", first, second)
	}
	s.devices.mu.Lock()
	n := len(s.devices.terms)
	s.devices.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d sessions left", n)
	}
}

// Turning the terminal off while an open waits for the UI ends that open and
// tells the UI to close the session it was asked to start.
func TestDeviceTerminalOpenPendingWhenTerminalTurnedOff(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	a := s.agent(t, liveSession(t, s, api.RoleDeveloper).ID)
	d := newTermDevice(t, s, b, "laptop", true)
	status := make(chan int, 1)
	go func() {
		st, _ := a.do("POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{Cwd: "hang"})
		status <- st
	}()
	opened := <-d.seq
	d.announceTerminal(false)
	if got := <-d.seq; got != "close:"+strings.TrimPrefix(opened, "open:") {
		t.Fatalf("after %q the UI saw %q", opened, got)
	}
	if st := <-status; st != 503 {
		t.Fatalf("open status %d", st)
	}
}

func TestDeviceTerminalKeepsSplitCharacters(t *testing.T) {
	tm := &deviceTerm{state: "running", changed: make(chan struct{})}
	tm.appendLocked([]byte{0xE2})
	if tm.readableLocked() != 0 {
		t.Fatal("a partial character is readable")
	}
	tm.appendLocked([]byte{0x82, 0xAC})
	if out := tm.takeLocked(); out.Output != "\u20ac" || out.More || out.Ended {
		t.Fatalf("%+v", out)
	}
	// A character cut by the read size moves to the next read whole.
	tm.appendLocked([]byte(strings.Repeat("a", deviceTermReadMax-1) + "\u20ac"))
	if out := tm.takeLocked(); len(out.Output) != deviceTermReadMax-1 || !out.More {
		t.Fatalf("%d bytes more %v", len(out.Output), out.More)
	}
	if out := tm.takeLocked(); out.Output != "\u20ac" || out.More {
		t.Fatalf("%+v", out)
	}
	// A partial character is flushed once the session ended.
	tm.appendLocked([]byte{0xE2, 0x82})
	tm.endLocked("exited", nil)
	if out := tm.takeLocked(); out.Output != "\ufffd" || !out.Ended {
		t.Fatalf("%+v", out)
	}
}

func TestDeviceTerminalMalformedOutputDrains(t *testing.T) {
	tm := &deviceTerm{state: "running", changed: make(chan struct{})}
	tm.appendLocked([]byte(strings.Repeat("\x80", deviceTermReadMax+1)))
	var reads int
	for tm.readableLocked() > 0 {
		before := len(tm.buf)
		tm.takeLocked()
		if len(tm.buf) >= before {
			t.Fatal("a read made no progress")
		}
		reads++
	}
	tm.endLocked("exited", nil)
	if out := tm.takeLocked(); !out.Ended {
		t.Fatalf("the end is never reported: %+v after %d reads", out, reads)
	}
}

// Ended sessions that were not closed yet do not count against the limits.
func TestDeviceTerminalLimitCountsRunningSessionsOnly(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	a := s.agent(t, session.ID)
	d := newTermDevice(t, s, b, "laptop", true)
	ids := make([]string, 0, deviceTermMaxPerUser)
	for range deviceTermMaxPerUser {
		ids = append(ids, termCall[api.UIDeviceTerminal](t, a, 200, "/api/devices/terminal/open", api.UIDeviceTerminalOpen{}).ID)
	}
	a.fails(503, api.CodeUnavailable, "POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{})
	// The UI reports the first session as exited; it stays listed until closed.
	d.write(termWire{Type: "terminal_exit", ID: ids[0]})
	s.devices.mu.Lock()
	ended := s.devices.terms[ids[0]]
	s.devices.mu.Unlock()
	for {
		s.devices.mu.Lock()
		state := ended.state
		changed := ended.changed
		s.devices.mu.Unlock()
		if state == "ended" {
			break
		}
		<-changed
	}
	termCall[api.UIDeviceTerminal](t, a, 200, "/api/devices/terminal/open", api.UIDeviceTerminalOpen{})
}

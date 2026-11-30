package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
)

type deviceTestTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}
type deviceTestForward struct {
	Target  deviceTestTarget `json:"target"`
	Address string           `json:"address"`
}
type deviceTestInfo struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	PortMode string              `json:"port_mode"`
	Forwards []deviceTestForward `json:"forwards"`
}
type deviceTestMessage struct {
	Type     string             `json:"type"`
	ID       string             `json:"id,omitempty"`
	Name     string             `json:"name,omitempty"`
	PortMode string             `json:"port_mode,omitempty"`
	Targets  []deviceTestTarget `json:"targets,omitempty"`
	Terminal bool               `json:"terminal"`
	Approved bool               `json:"approved"`
	Reason   string             `json:"reason,omitempty"`
	Owner    string             `json:"owner,omitempty"`
	Target   deviceTestTarget   `json:"target"`
	Device   deviceTestInfo     `json:"device"`
}
type fakeUIDevice struct {
	t    *testing.T
	s    *Server
	b    *browser
	ws   *websocket.Conn
	info deviceTestInfo
}

func newFakeUIDevice(t *testing.T, s *Server, b *browser, name, mode string, targets ...deviceTestTarget) *fakeUIDevice {
	t.Helper()
	ws, res, err := websocket.Dial(t.Context(), b.srv.URL+"/api/ui/device", &websocket.DialOptions{HTTPHeader: tunnelHeaders(s), Subprotocols: []string{"ui.device.v1"}})
	if err != nil {
		t.Fatalf("device handshake: %v (%v)", err, res)
	}
	t.Cleanup(func() { ws.CloseNow() })
	d := &fakeUIDevice{t: t, s: s, b: b, ws: ws}
	d.announce(name, mode, targets...)
	return d
}
func (d *fakeUIDevice) read() deviceTestMessage {
	d.t.Helper()
	var m deviceTestMessage
	if err := wsjson.Read(d.t.Context(), d.ws, &m); err != nil {
		d.t.Fatal(err)
	}
	return m
}
func (d *fakeUIDevice) send(m deviceTestMessage) {
	d.t.Helper()
	if err := wsjson.Write(d.t.Context(), d.ws, m); err != nil {
		d.t.Fatal(err)
	}
}
func (d *fakeUIDevice) announce(name, mode string, targets ...deviceTestTarget) {
	d.t.Helper()
	d.send(deviceTestMessage{Type: "announce", Name: name, PortMode: mode, Targets: targets})
	m := d.read()
	if m.Type != "announced" {
		d.t.Fatalf("announce: %+v", m)
	}
	d.info = m.Device
}

// The fake device connects to a real target before opening the return stream.
func (d *fakeUIDevice) connect(m deviceTestMessage, target string) <-chan struct{} {
	d.t.Helper()
	if m.Type != "connect" {
		d.t.Fatalf("connect: %+v", m)
	}
	tcp, err := net.Dial("tcp", target)
	if err != nil {
		d.t.Fatal(err)
	}
	ws, res, err := websocket.Dial(d.t.Context(), d.b.srv.URL+"/api/ui/device/"+d.info.ID+"/streams/"+m.ID, &websocket.DialOptions{HTTPHeader: tunnelHeaders(d.s), Subprotocols: []string{"ui.device.stream.v1"}})
	if err != nil {
		tcp.Close()
		d.t.Fatalf("stream handshake: %v (%v)", err, res)
	}
	d.t.Cleanup(func() { ws.CloseNow(); tcp.Close() })
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer tcp.Close()
		defer ws.CloseNow()
		c := websocket.NetConn(d.t.Context(), ws, websocket.MessageBinary)
		ended := make(chan struct{})
		go func() { defer close(ended); io.Copy(tcp, c); tcp.Close() }()
		io.Copy(c, tcp)
		ws.CloseNow()
		<-ended
	}()
	return done
}
func deviceEcho(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { l.Close(); <-done })
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	return l.Addr().String()
}
func deviceRoundtrip(t *testing.T, c net.Conn) {
	t.Helper()
	payload := strings.Repeat("opaque\x00tcp", 20000)
	done := make(chan error, 1)
	go func() { _, err := io.WriteString(c, payload); done <- err }()
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Fatal("TCP bytes changed")
	}
}
func deviceDial(t *testing.T, address string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func deviceClosed(t *testing.T, c net.Conn, done <-chan struct{}) {
	t.Helper()
	if done != nil {
		<-done
	}
	var b [1]byte
	if _, err := c.Read(b[:]); err == nil {
		t.Fatal("connection survived revocation")
	}
}
func deviceListenerClosed(t *testing.T, address string) {
	t.Helper()
	c, err := net.Dial("tcp", address)
	if err == nil {
		c.Close()
		t.Fatal("listener survived revocation")
	}
}
func deviceOpenAsync(t *testing.T, s *Server, session string, target deviceTestTarget) <-chan *http.Response {
	t.Helper()
	out := make(chan *http.Response, 1)
	go func() {
		rec := socketDo(t, s, "POST", "/api/devices/ports/open", map[string]any{"host": target.Host, "port": target.Port}, session)
		out <- rec.Result()
	}()
	return out
}
func deviceOpenResult(t *testing.T, out <-chan *http.Response, status int) deviceTestForward {
	t.Helper()
	res := <-out
	defer res.Body.Close()
	if res.StatusCode != status {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("open status %d: %s", res.StatusCode, body)
	}
	var f deviceTestForward
	if status == 200 {
		if err := json.NewDecoder(res.Body).Decode(&f); err != nil {
			t.Fatal(err)
		}
	}
	return f
}
func TestUIDeviceManualAndRevocation(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	targets := []deviceTestTarget{{Port: 3001}, {Host: "lan.example", Port: 3002}}
	d := newFakeUIDevice(t, s, b, "laptop", "manual", targets...)
	if len(d.info.Forwards) != 2 {
		t.Fatalf("manual forwards: %+v", d.info)
	}
	agent := s.agent(t, session.ID)
	agent.fails(403, api.CodeForbidden, "POST", "/api/devices/ports/open", map[string]any{"port": 3001})
	c := deviceDial(t, d.info.Forwards[0].Address)
	done := d.connect(d.read(), deviceEcho(t))
	deviceRoundtrip(t, c)
	removed := d.info.Forwards[0].Address
	d.announce("laptop", "manual", targets[1])
	deviceListenerClosed(t, removed)
	deviceClosed(t, c, done)
	if len(d.info.Forwards) != 1 {
		t.Fatal(d.info)
	}
	remaining := d.info.Forwards[0].Address
	c = deviceDial(t, remaining)
	done = d.connect(d.read(), deviceEcho(t))
	deviceRoundtrip(t, c)
	d.announce("laptop", "off")
	deviceListenerClosed(t, remaining)
	deviceClosed(t, c, done)
	agent.fails(403, api.CodeForbidden, "POST", "/api/devices/ports/open", map[string]any{"device": "laptop", "port": 3001})
}
func TestUIDeviceAgentPorts(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	d := newFakeUIDevice(t, s, b, "desktop", "agents")
	out := deviceOpenAsync(t, s, session.ID, deviceTestTarget{Port: 3456})
	probe := d.connect(d.read(), deviceEcho(t))
	f := deviceOpenResult(t, out, 200)
	<-probe
	if f.Address == "" || f.Target.Host != "127.0.0.1" {
		t.Fatal(f)
	}
	c := deviceDial(t, f.Address)
	done := d.connect(d.read(), deviceEcho(t))
	deviceRoundtrip(t, c)
	other := liveSession(t, s, api.RoleReviewer)
	s.agent(t, other.ID).fails(403, api.CodeForbidden, "POST", "/api/devices/ports/close", map[string]any{"port": 3456})
	okJSON[map[string]any](t, s.agent(t, session.ID), 200, "POST", "/api/devices/ports/close", map[string]any{"port": 3456})
	deviceListenerClosed(t, f.Address)
	deviceClosed(t, c, done)
	// Disconnect closes both the listener and established streams before removal is observed.
	out = deviceOpenAsync(t, s, session.ID, deviceTestTarget{Port: 3457})
	probe = d.connect(d.read(), deviceEcho(t))
	f = deviceOpenResult(t, out, 200)
	<-probe
	c = deviceDial(t, f.Address)
	done = d.connect(d.read(), deviceEcho(t))
	deviceRoundtrip(t, c)
	s.devices.mu.Lock()
	gone := s.devices.devices[d.info.ID].done
	s.devices.mu.Unlock()
	d.ws.CloseNow()
	<-gone
	// Completion follows listener/connection teardown and registry removal.
	okJSON[map[string]any](t, s.agent(t, session.ID), 200, "GET", "/api/devices", nil)
	deviceListenerClosed(t, f.Address)
	deviceClosed(t, c, done)
}
func TestUIDeviceApprovalAndRefusal(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	d := newFakeUIDevice(t, s, b, "desktop", "agents")
	target := deviceTestTarget{Host: "lan.example", Port: 4567}
	out := deviceOpenAsync(t, s, session.ID, target)
	m := d.read()
	if m.Type != "approve" || m.Target != target {
		t.Fatal(m)
	}
	// The approval names who asks, so the user can tell an agent from their own request.
	if m.Owner != "agent" {
		t.Fatalf("approve owner = %q, want the agent's name", m.Owner)
	}
	list := okJSON[struct {
		Devices []deviceTestInfo `json:"devices"`
	}](t, s.agent(t, session.ID), 200, "GET", "/api/devices", nil)
	if len(list.Devices[0].Forwards) != 0 {
		t.Fatal("listener opened before approval")
	}
	d.send(deviceTestMessage{Type: "approval", ID: m.ID, Approved: false, Reason: "user denied"})
	deviceOpenResult(t, out, 403)
	out = deviceOpenAsync(t, s, session.ID, target)
	m = d.read()
	d.send(deviceTestMessage{Type: "approval", ID: m.ID, Approved: true})
	probe := d.connect(d.read(), deviceEcho(t))
	f := deviceOpenResult(t, out, 200)
	<-probe
	if f.Target != target {
		t.Fatal(f)
	}
	out = deviceOpenAsync(t, s, session.ID, deviceTestTarget{Port: 5678})
	m = d.read()
	d.send(deviceTestMessage{Type: "refused", ID: m.ID, Reason: "connection refused"})
	deviceOpenResult(t, out, 503)
	// Inject an expiry event rather than relying on a short wall-clock timeout.
	out = deviceOpenAsync(t, s, session.ID, deviceTestTarget{Host: "other.example", Port: 4567})
	m = d.read()
	s.devices.mu.Lock()
	pending := s.devices.devices[d.info.ID].pending[m.ID]
	pending.expire()
	s.devices.mu.Unlock()
	deviceOpenResult(t, out, 503)
}
func TestUIDeviceAccessSelectionAndSettings(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	a := s.agent(t, session.ID)
	a.fails(403, api.CodeForbidden, "GET", "/api/ui/device", nil)
	a.fails(403, api.CodeForbidden, "GET", "/api/ui/device/unknown/streams/unknown", nil)
	d := newFakeUIDevice(t, s, b, "one", "agents")
	newFakeUIDevice(t, s, b, "two", "off")
	// Only enabled devices participate in implicit selection.
	out := deviceOpenAsync(t, s, session.ID, deviceTestTarget{Port: 6000})
	m := d.read()
	d.send(deviceTestMessage{Type: "refused", ID: m.ID, Reason: "closed"})
	deviceOpenResult(t, out, 503)
	newFakeUIDevice(t, s, b, "three", "agents")
	a.fails(409, api.CodeConflict, "POST", "/api/devices/ports/open", map[string]any{"port": 6000})
	d.send(deviceTestMessage{Type: "announce", Name: "one", PortMode: "invalid"})
	if m = d.read(); m.Type != "error" {
		t.Fatal(m)
	}
	d.announce("one", "off")
	for _, tc := range []struct {
		header, value, protocol string
		status                  int
	}{{"Authorization", "", "ui.device.v1", 401}, {"Origin", "https://foreign.example", "ui.device.v1", 403}, {"", "", "wrong", 400}} {
		h := tunnelHeaders(s)
		if tc.header != "" {
			h.Set(tc.header, tc.value)
		}
		ws, res, err := websocket.Dial(context.Background(), b.srv.URL+"/api/ui/device", &websocket.DialOptions{HTTPHeader: h, Subprotocols: []string{tc.protocol}})
		if ws != nil {
			ws.CloseNow()
		}
		if err == nil || res == nil || res.StatusCode != tc.status {
			t.Fatalf("access %+v: %v (%v)", tc, err, res)
		}
	}
}

func TestUIDeviceSettingsCancelRequestsAndReconcile(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	d := newFakeUIDevice(t, s, b, "desktop", "agents")
	out := deviceOpenAsync(t, s, session.ID, deviceTestTarget{Host: "nas.local", Port: 8080})
	approval := d.read()
	// Reads and announcements continue while approval is outstanding.
	d.announce("desktop", "agents")
	deviceOpenResult(t, out, 503)
	d.send(deviceTestMessage{Type: "approval", ID: approval.ID, Approved: true})
	if m := d.read(); m.Type != "error" {
		t.Fatal(m)
	}
	out = deviceOpenAsync(t, s, session.ID, deviceTestTarget{Port: 8081})
	connect := d.read()
	s.devices.mu.Lock()
	s.devices.devices[d.info.ID].pending[connect.ID].expire()
	s.devices.mu.Unlock()
	deviceOpenResult(t, out, 503)
	ws, res, err := websocket.Dial(t.Context(), b.srv.URL+"/api/ui/device/"+d.info.ID+"/streams/"+connect.ID, &websocket.DialOptions{HTTPHeader: tunnelHeaders(s), Subprotocols: []string{"ui.device.stream.v1"}})
	if ws != nil {
		ws.CloseNow()
	}
	if err == nil || res == nil || res.StatusCode != 404 {
		t.Fatalf("expired stream: %v (%v)", err, res)
	}
	out = deviceOpenAsync(t, s, session.ID, deviceTestTarget{Port: 8082})
	probe := d.connect(d.read(), deviceEcho(t))
	f := deviceOpenResult(t, out, 200)
	<-probe
	d.announce("desktop", "manual", deviceTestTarget{Port: 8083})
	deviceListenerClosed(t, f.Address)
	if len(d.info.Forwards) != 1 || d.info.Forwards[0].Target.Port != 8083 {
		t.Fatal(d.info)
	}
	// Invalid snapshots leave the last acknowledged listeners intact.
	d.send(deviceTestMessage{Type: "announce", Name: "desktop", PortMode: "manual", Targets: []deviceTestTarget{{Port: 0}}})
	if m := d.read(); m.Type != "error" {
		t.Fatal(m)
	}
	c := deviceDial(t, d.info.Forwards[0].Address)
	done := d.connect(d.read(), deviceEcho(t))
	deviceRoundtrip(t, c)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	deviceListenerClosed(t, d.info.Forwards[0].Address)
	deviceClosed(t, c, done)
}

func TestUIDeviceStreamFramingAndRefusedLocalTCP(t *testing.T) {
	for _, kind := range []websocket.MessageType{websocket.MessageText, websocket.MessageBinary} {
		t.Run(kind.String(), func(t *testing.T) {
			s := newTestServer(t)
			b := newBrowser(t, s)
			d := newFakeUIDevice(t, s, b, "desktop", "manual", deviceTestTarget{Port: 8000})
			c := deviceDial(t, d.info.Forwards[0].Address)
			m := d.read()
			ws, _, err := websocket.Dial(t.Context(), b.srv.URL+"/api/ui/device/"+d.info.ID+"/streams/"+m.ID, &websocket.DialOptions{HTTPHeader: tunnelHeaders(s), Subprotocols: []string{"ui.device.stream.v1"}})
			if err != nil {
				t.Fatal(err)
			}
			defer ws.CloseNow()
			payload := []byte("text forbidden")
			if kind == websocket.MessageBinary {
				payload = []byte(strings.Repeat("x", 65537))
			}
			_ = ws.Write(t.Context(), kind, payload)
			// An oversized message may deliver its bounded prefix before the framing
			// violation is detected. Assert EOF, never a particular partial-byte count.
			_, _ = io.Copy(io.Discard, c)
			_, _, err = ws.Read(t.Context())
			if err == nil {
				t.Fatal("invalid stream frame survived")
			}
			c = deviceDial(t, d.info.Forwards[0].Address)
			m = d.read()
			d.send(deviceTestMessage{Type: "refused", ID: m.ID, Reason: "not allowed"})
			deviceClosed(t, c, nil)
		})
	}
}

func TestUIDeviceControlFraming(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind websocket.MessageType
		data []byte
	}{{"binary", websocket.MessageBinary, []byte(`{}`)}, {"json", websocket.MessageText, []byte(`{`)}, {"large", websocket.MessageText, []byte(strings.Repeat("x", 128*1024+1))}} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			b := newBrowser(t, s)
			d := newFakeUIDevice(t, s, b, "desktop", "manual", deviceTestTarget{Port: 8000})
			_ = d.ws.Write(t.Context(), tc.kind, tc.data)
			if _, _, err := d.ws.Read(t.Context()); err == nil {
				t.Fatal("invalid control frame survived")
			}
		})
	}
}

func TestUIDeviceForwardLimitOnSettings(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	d := newFakeUIDevice(t, s, b, "desktop", "agents")
	out := deviceOpenAsync(t, s, session.ID, deviceTestTarget{Port: 9000})
	probe := d.connect(d.read(), deviceEcho(t))
	deviceOpenResult(t, out, 200)
	<-probe
	targets := make([]deviceTestTarget, deviceMaxTargets)
	for i := range targets {
		targets[i] = deviceTestTarget{Port: 10000 + i}
	}
	d.send(deviceTestMessage{Type: "announce", Name: "desktop", PortMode: "agents", Targets: targets})
	// The user's targets fill the bound; the agent's forward gives way.
	m := d.read()
	if m.Type != "announced" || len(m.Device.Forwards) != deviceMaxTargets {
		t.Fatalf("forwards exceeding bound or snapshot refused: %+v", m)
	}
}

// Reusing an approved target must not resurrect it if its owner revokes it
// while another agent is still waiting for that reuse's probe.
func TestUIDeviceCloseCancelsConcurrentReuse(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	owner := liveSession(t, s, api.RoleDeveloper)
	other := liveSession(t, s, api.RoleReviewer)
	d := newFakeUIDevice(t, s, b, "desktop", "agents")
	target := deviceTestTarget{Host: "nas.local", Port: 8000}
	out := deviceOpenAsync(t, s, owner.ID, target)
	m := d.read()
	d.send(deviceTestMessage{Type: "approval", ID: m.ID, Approved: true})
	probe := d.connect(d.read(), deviceEcho(t))
	f := deviceOpenResult(t, out, 200)
	<-probe
	reuse := deviceOpenAsync(t, s, other.ID, target)
	m = d.read()
	if m.Type != "connect" {
		t.Fatal(m)
	}
	okJSON[map[string]any](t, s.agent(t, owner.ID), 200, "POST", "/api/devices/ports/close", map[string]any{"host": target.Host, "port": target.Port})
	ws, res, err := websocket.Dial(t.Context(), b.srv.URL+"/api/ui/device/"+d.info.ID+"/streams/"+m.ID, &websocket.DialOptions{HTTPHeader: tunnelHeaders(s), Subprotocols: []string{"ui.device.stream.v1"}})
	if ws != nil {
		ws.CloseNow()
	}
	if err == nil || res == nil || res.StatusCode != 404 {
		t.Fatalf("revoked reuse accepted a stream: %v (%v)", err, res)
	}
	deviceOpenResult(t, reuse, 503)
	deviceListenerClosed(t, f.Address)
	list := okJSON[struct {
		Devices []deviceTestInfo `json:"devices"`
	}](t, s.agent(t, owner.ID), 200, "GET", "/api/devices", nil)
	if len(list.Devices[0].Forwards) != 0 {
		t.Fatal("revoked target resurrected")
	}
}

func TestUIDeviceLargeSettingsControlBudget(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	d := newFakeUIDevice(t, s, b, "desktop", "off")
	// Control messages have their own 128KiB budget; full snapshots repeat targets
	// in both the allowlist and the returned listener inventory.
	d.ws.SetReadLimit(128 * 1024)
	host := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	targets := make([]deviceTestTarget, deviceMaxTargets)
	for i := range targets {
		targets[i] = deviceTestTarget{Host: host, Port: 10000 + i}
	}
	raw, err := json.Marshal(deviceTestMessage{Type: "announce", Name: "desktop", PortMode: "manual", Targets: targets})
	if err != nil {
		t.Fatal(err)
	}
	// Insignificant JSON whitespace is valid within the announced control budget.
	raw = append(raw, []byte(strings.Repeat(" ", 96*1024-len(raw)))...)
	if err = d.ws.Write(t.Context(), websocket.MessageText, raw); err != nil {
		t.Fatal(err)
	}
	m := d.read()
	if m.Type != "announced" || len(m.Device.Forwards) != deviceMaxTargets {
		t.Fatal(m.Type, len(m.Device.Forwards))
	}
	encoded, err := json.Marshal(m)
	if err != nil || len(encoded) > 128*1024 {
		t.Fatalf("control response %d bytes: %v", len(encoded), err)
	}
}

func TestUIDeviceReservesBothConnectionDirections(t *testing.T) {
	// Admission reserves both TCP and WebSocket endpoints, including when the UI
	// has not answered yet. No timing or concurrent scheduling decides the cap.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := &deviceForward{ctx: ctx, cancel: cancel, connections: map[net.Conn]struct{}{}}
	for i := 0; i < deviceMaxConnections/2; i++ {
		left, right := net.Pipe()
		t.Cleanup(func() { left.Close(); right.Close() })
		if !f.reserveTCP(left) {
			t.Fatalf("connection %d refused before capacity", i)
		}
	}
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	if f.reserveTCP(left) {
		t.Fatal("pending TCP admitted without room for its return stream")
	}
}

// announceRaw sends an announcement and returns the first answer of the
// announce itself; terminal_close messages queued before it are skipped.
func (d *fakeUIDevice) announceRaw(m deviceTestMessage) deviceTestMessage {
	d.t.Helper()
	m.Type = "announce"
	d.send(m)
	for {
		got := d.read()
		if got.Type == "announced" || got.Type == "error" {
			return got
		}
	}
}

// openTerminalOn starts a terminal session of the agent on the fake device and
// answers the UI's side of it.
func openTerminalOn(t *testing.T, s *Server, d *fakeUIDevice, session string) *deviceTerm {
	t.Helper()
	type result struct {
		term *deviceTerm
		err  error
	}
	out := make(chan result, 1)
	go func() {
		term, err := s.startDeviceTerminal(context.Background(), board.Actor{Role: api.RoleDeveloper, Session: session}, "", "", "", 0, 0, false)
		out <- result{term, err}
	}()
	m := d.read()
	if m.Type != "terminal_open" {
		t.Fatalf("terminal open: %+v", m)
	}
	d.send(deviceTestMessage{Type: "terminal_opened", ID: m.ID})
	r := <-out
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.term
}

func deviceTermEnded(s *Server, term *deviceTerm) string {
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	if term.state != "ended" {
		return ""
	}
	return term.endReason
}

// The user's snapshot over the forward limit still turns the terminal off: the
// user's named targets win and agent-made forwards give way.
func TestUIDeviceRevocationOverLimitStillTurnsTerminalOff(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	a := s.agent(t, session.ID)
	d := newFakeUIDevice(t, s, b, "desktop", "agents")
	if m := d.announceRaw(deviceTestMessage{Name: "desktop", PortMode: "agents", Terminal: true}); m.Type != "announced" {
		t.Fatalf("%+v", m)
	}
	out := deviceOpenAsync(t, s, session.ID, deviceTestTarget{Port: 9000})
	probe := d.connect(d.read(), deviceEcho(t))
	agentForward := deviceOpenResult(t, out, 200)
	<-probe
	term := openTerminalOn(t, s, d, session.ID)
	targets := make([]deviceTestTarget, deviceMaxTargets)
	for i := range targets {
		targets[i] = deviceTestTarget{Port: 10000 + i}
	}
	m := d.announceRaw(deviceTestMessage{Name: "desktop", PortMode: "agents", Targets: targets})
	if m.Type != "announced" {
		t.Fatalf("snapshot of the user refused: %+v", m)
	}
	if len(m.Device.Forwards) != deviceMaxTargets {
		t.Fatalf("%d forwards, want the %d named targets", len(m.Device.Forwards), deviceMaxTargets)
	}
	deviceListenerClosed(t, agentForward.Address)
	if reason := deviceTermEnded(s, term); reason != "terminal turned off" {
		t.Fatalf("session end %q", reason)
	}
	a.fails(403, api.CodeForbidden, "POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{})
}

// A part of the snapshot that is refused never keeps a revocation from taking
// effect: here the name is taken by another device.
func TestUIDeviceRefusedSnapshotStillRevokes(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	a := s.agent(t, session.ID)
	target := deviceTestTarget{Port: 3001}
	d := newFakeUIDevice(t, s, b, "desktop", "manual", target)
	newFakeUIDevice(t, s, b, "other", "off")
	if m := d.announceRaw(deviceTestMessage{Name: "desktop", PortMode: "manual", Targets: []deviceTestTarget{target}, Terminal: true}); m.Type != "announced" {
		t.Fatalf("%+v", m)
	}
	term := openTerminalOn(t, s, d, session.ID)
	s.devices.mu.Lock()
	var listener string
	for _, f := range s.devices.devices[d.info.ID].forwards {
		listener = f.listener.Addr().String()
	}
	s.devices.mu.Unlock()
	if m := d.announceRaw(deviceTestMessage{Name: "other", PortMode: "manual"}); m.Type != "error" {
		t.Fatalf("snapshot with a taken name accepted: %+v", m)
	}
	deviceListenerClosed(t, listener)
	if reason := deviceTermEnded(s, term); reason != "terminal turned off" {
		t.Fatalf("session end %q", reason)
	}
	a.fails(403, api.CodeForbidden, "POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{Device: "desktop"})
}

// The same holds for a snapshot that is malformed in its targets.
func TestUIDeviceMalformedSnapshotStillTurnsTerminalOff(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	d := newFakeUIDevice(t, s, b, "desktop", "off")
	if m := d.announceRaw(deviceTestMessage{Name: "desktop", PortMode: "off", Terminal: true}); m.Type != "announced" {
		t.Fatalf("%+v", m)
	}
	term := openTerminalOn(t, s, d, session.ID)
	targets := make([]deviceTestTarget, deviceMaxTargets+1)
	for i := range targets {
		targets[i] = deviceTestTarget{Port: 10000 + i}
	}
	if m := d.announceRaw(deviceTestMessage{Name: "desktop", PortMode: "off", Targets: targets}); m.Type != "error" {
		t.Fatalf("accepted too many targets: %+v", m)
	}
	if reason := deviceTermEnded(s, term); reason != "terminal turned off" {
		t.Fatalf("session end %q", reason)
	}
}

// An agent-made forward goes with the agent session that opened it.
func TestUIDeviceAgentForwardEndsWithItsSession(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	session := liveSession(t, s, api.RoleDeveloper)
	d := newFakeUIDevice(t, s, b, "desktop", "agents")
	out := deviceOpenAsync(t, s, session.ID, deviceTestTarget{Port: 9000})
	probe := d.connect(d.read(), deviceEcho(t))
	f := deviceOpenResult(t, out, 200)
	<-probe
	s.devices.mu.Lock()
	var fwd *deviceForward
	for _, x := range s.devices.devices[d.info.ID].forwards {
		fwd = x
	}
	s.devices.mu.Unlock()
	if err := s.board.EndSession(context.Background(), session.ID, "test"); err != nil {
		t.Fatal(err)
	}
	<-fwd.ctx.Done()
	deviceListenerClosed(t, f.Address)
	s.devices.mu.Lock()
	n := len(s.devices.devices[d.info.ID].forwards)
	s.devices.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d forwards left", n)
	}
}

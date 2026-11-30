package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
	"github.com/scolastico-dev/one-man-office/internal/api"
)

const deviceControlMessageLimit = 128 * 1024

func deviceProtocol(w http.ResponseWriter, r *http.Request, protocol string) bool {
	if !slices.ContainsFunc(strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ","), func(p string) bool { return strings.TrimSpace(p) == protocol }) {
		writeError(w, r, api.Errorf(api.CodeBadRequest, "%s subprotocol is required", protocol))
		return false
	}
	return true
}
func (s *Server) deviceChannel(w http.ResponseWriter, r *http.Request) {
	if !deviceProtocol(w, r, api.FeatureUIDevice) {
		return
	}
	s.devices.mu.Lock()
	if s.devices.devices == nil {
		s.devices.devices = map[string]*uiDevice{}
	}
	if s.devices.terms == nil {
		s.devices.terms = map[string]*deviceTerm{}
	}
	if len(s.devices.devices) >= deviceMaxDevices || s.ctx.Err() != nil {
		s.devices.mu.Unlock()
		writeError(w, r, api.Errorf(api.CodeUnavailable, "device channel capacity reached or server stopping"))
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	d := &uiDevice{id: uuid.NewString(), ctx: ctx, cancel: cancel, done: make(chan struct{}), out: make(chan api.UIDeviceMessage, 64), forwards: map[api.UIDeviceTarget]*deviceForward{}, pending: map[string]*devicePending{}}
	s.devices.devices[d.id] = d
	s.devices.mu.Unlock()
	defer s.removeDevice(d)
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{api.FeatureUIDevice}, InsecureSkipVerify: true})
	if err != nil {
		return
	}
	// BrowserHandler enforces Host/Origin, including configured aliases. Agent
	// identity is rejected by the userOnly route wrapper before this handshake.
	defer ws.CloseNow()
	stop := context.AfterFunc(ctx, func() { ws.CloseNow() })
	defer stop()
	ws.SetReadLimit(deviceControlMessageLimit)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-d.out:
				writeCtx, end := context.WithTimeout(ctx, deviceConnectTimeout)
				err := wsjson.Write(writeCtx, ws, m)
				end()
				if err != nil {
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-writerDone }()
	first, endFirst := context.WithTimeout(ctx, deviceConnectTimeout)
	defer endFirst()
	for {
		readCtx := ctx
		if d.revision == 0 {
			readCtx = first
		}
		kind, data, err := ws.Read(readCtx)
		if err != nil {
			return
		}
		if kind != websocket.MessageText {
			_ = ws.Close(websocket.StatusUnsupportedData, "device control messages must be text JSON")
			return
		}
		var m api.UIDeviceMessage
		if err = json.Unmarshal(data, &m); err != nil {
			_ = ws.Close(websocket.StatusInvalidFramePayloadData, "invalid device JSON")
			return
		}
		// Unknown IDs are echoed in errors, so bound them independently of the
		// JSON envelope. Reasons are display text, never unbounded diagnostics.
		if len(m.ID) > 128 || len(m.Reason) > 1024 {
			select {
			case d.out <- api.UIDeviceMessage{Type: "error", Code: api.CodeValidation, Reason: "request id or reason is too long"}:
			case <-ctx.Done():
				return
			}
			continue
		}
		reply := api.UIDeviceMessage{}
		switch m.Type {
		case "announce":
			info, err := s.announceDevice(d, m)
			if err != nil {
				var apiErr *api.Error
				code, reason := api.CodeInternal, "device settings failed"
				if errors.As(err, &apiErr) {
					code, reason = apiErr.Code, apiErr.Message
				}
				reply = api.UIDeviceMessage{Type: "error", Code: code, Reason: reason}
			} else {
				endFirst()
				reply = api.UIDeviceMessage{Type: "announced", Device: &info}
			}
		case "approval", "refused":
			s.devices.mu.Lock()
			p := d.pending[m.ID]
			valid := p != nil && !p.claimed && p.ctx.Err() == nil && (m.Type == "approval" && p.kind == "approve" || m.Type == "refused" && p.kind == "connect")
			if valid {
				p.claimed = true
				reason := m.Reason
				if !m.Approved && reason == "" {
					reason = "denied by UI"
				}
				if m.Type == "refused" && reason == "" {
					reason = "stream refused by UI"
				}
				p.result <- deviceAnswer{approved: m.Approved, reason: reason}
			}
			s.devices.mu.Unlock()
			if !valid {
				reply = api.UIDeviceMessage{Type: "error", ID: m.ID, Code: string(api.CodeNotFound), Reason: "unknown, expired or already answered request"}
			}
		case "terminal_opened", "terminal_refused", "terminal_output", "terminal_exit":
			reply, _ = s.handleDeviceTerminalMessage(d, m)
		default:
			reply = api.UIDeviceMessage{Type: "error", ID: m.ID, Code: string(api.CodeBadRequest), Reason: "unknown device message type"}
		}
		if reply.Type != "" {
			select {
			case d.out <- reply:
			case <-ctx.Done():
				return
			}
		}
	}
}

func (s *Server) deviceStream(w http.ResponseWriter, r *http.Request) {
	if !deviceProtocol(w, r, api.UIDeviceStreamProtocol) {
		return
	}
	s.devices.mu.Lock()
	d := s.devices.devices[r.PathValue("device")]
	var p *devicePending
	if d != nil {
		p = d.pending[r.PathValue("stream")]
	}
	if p == nil || p.kind != "connect" || p.claimed || p.ctx.Err() != nil || p.forward.ctx.Err() != nil {
		s.devices.mu.Unlock()
		writeError(w, r, api.Errorf(api.CodeNotFound, "unknown, expired or already used device stream"))
		return
	}
	p.claimed = true
	s.devices.mu.Unlock()
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{api.UIDeviceStreamProtocol}, InsecureSkipVerify: true})
	if err != nil {
		p.expire()
		return
	}
	defer ws.CloseNow()
	// The request deadline bounds only admission. The established TCP stream lasts
	// until its forward/channel is revoked or either endpoint closes it.
	ctx, cancel := context.WithCancel(p.forward.ctx)
	defer cancel()
	c := &forwardTunnelConn{Conn: websocket.NetConn(ctx, ws, websocket.MessageBinary), cancel: cancel}
	ws.SetReadLimit(forwardTunnelMessageLimit)
	stop := context.AfterFunc(ctx, func() { ws.CloseNow() })
	defer stop()
	defer c.Close()
	done := make(chan struct{})
	s.devices.mu.Lock()
	if p.ctx.Err() != nil || p.forward.ctx.Err() != nil {
		s.devices.mu.Unlock()
		return
	}
	p.forward.connections[c] = struct{}{}
	p.result <- deviceAnswer{conn: c, done: done}
	s.devices.mu.Unlock()
	defer func() { s.devices.mu.Lock(); delete(p.forward.connections, c); s.devices.mu.Unlock() }()
	select {
	case <-done:
	case <-ctx.Done():
	case <-r.Context().Done():
	}
}

func (s *Server) serveDeviceListener(d *uiDevice, f *deviceForward) {
	if !s.background(func(ctx context.Context) {
		for {
			tcp, err := f.listener.Accept()
			if err != nil {
				return
			}
			s.devices.mu.Lock()
			if !f.reserveTCP(tcp) {
				s.devices.mu.Unlock()
				tcp.Close()
				continue
			}
			s.devices.mu.Unlock()
			if !s.background(func(context.Context) { s.pumpDeviceConnection(d, f, tcp) }) {
				s.devices.mu.Lock()
				delete(f.connections, tcp)
				f.slots -= 2
				s.devices.mu.Unlock()
				tcp.Close()
				return
			}
		}
	}) {
		f.close()
	}
}
func (s *Server) pumpDeviceConnection(d *uiDevice, f *deviceForward, tcp net.Conn) {
	defer tcp.Close()
	defer func() { s.devices.mu.Lock(); delete(f.connections, tcp); f.slots -= 2; s.devices.mu.Unlock() }()
	answer, err := s.requestDevice(f.ctx, d, f, "connect")
	if err != nil {
		return
	}
	defer answer.conn.Close()
	defer close(answer.done)
	ended := make(chan struct{})
	go func() { defer close(ended); io.Copy(tcp, answer.conn); tcp.Close() }()
	io.Copy(answer.conn, tcp)
	answer.conn.Close()
	tcp.Close()
	<-ended
}
func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	s.devices.mu.Lock()
	out := api.UIDeviceList{Devices: []api.UIDevice{}}
	for _, d := range s.devices.devices {
		if d.settings.Name != "" {
			out.Devices = append(out.Devices, d.wire())
		}
	}
	s.devices.mu.Unlock()
	sort.Slice(out.Devices, func(i, j int) bool { return out.Devices[i].Name < out.Devices[j].Name })
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) postDevicePortOpen(w http.ResponseWriter, r *http.Request) {
	var in api.UIDevicePortRequest
	if err := decode(w, r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	out, err := s.openDevicePort(r.Context(), actorFrom(r), in)
	reply(w, r, http.StatusOK, out, err)
}
func (s *Server) postDevicePortClose(w http.ResponseWriter, r *http.Request) {
	var in api.UIDevicePortRequest
	if err := decode(w, r, &in); err != nil {
		writeError(w, r, err)
		return
	}
	if err := s.closeDevicePort(actorFrom(r), in); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

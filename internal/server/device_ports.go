package server

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
)

const (
	deviceApprovalTimeout = 60 * time.Second
	deviceConnectTimeout  = 20 * time.Second
	deviceMaxTargets      = 128
	deviceMaxPending      = 128
	deviceMaxConnections  = 256
	deviceMaxDevices      = 32
)

// deviceRegistry owns ephemeral reverse forwards. Its lock covers state changes
// and synchronous revocation, never a network read/write or a user decision.
type deviceRegistry struct {
	mu      sync.Mutex
	devices map[string]*uiDevice
	terms   map[string]*deviceTerm
	wake    chan struct{}
}

type uiDevice struct {
	id       string
	settings api.UIDeviceMessage
	ctx      context.Context
	cancel   context.CancelFunc
	out      chan api.UIDeviceMessage
	done     chan struct{}
	revision uint64
	forwards map[api.UIDeviceTarget]*deviceForward
	pending  map[string]*devicePending
}

type deviceForward struct {
	target      api.UIDeviceTarget
	named       bool
	owner       string
	ownerName   string
	listener    net.Listener
	ctx         context.Context
	cancel      context.CancelFunc
	connections map[net.Conn]struct{}
	slots       int
}

type devicePending struct {
	kind    string
	forward *deviceForward
	result  chan deviceAnswer
	ctx     context.Context
	expire  context.CancelFunc
	claimed bool
}

type deviceAnswer struct {
	approved bool
	reason   string
	conn     net.Conn
	// done lets the stream HTTP handler retain ownership until its TCP pump ends.
	done chan struct{}
}

func normalizeDeviceTarget(t api.UIDeviceTarget) (api.UIDeviceTarget, error) {
	t.Host = strings.ToLower(strings.TrimSuffix(t.Host, "."))
	if t.Host == "" {
		t.Host = "127.0.0.1"
	}
	if t.Port < 1 || t.Port > 65535 {
		return t, api.Errorf(api.CodeValidation, "target port must be 1 to 65535")
	}
	if ip, err := netip.ParseAddr(t.Host); err == nil && ip.Zone() == "" {
		t.Host = ip.Unmap().String()
		return t, nil
	}
	if len(t.Host) > 253 {
		return t, api.Errorf(api.CodeValidation, "invalid target host")
	}
	for _, label := range strings.Split(t.Host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return t, api.Errorf(api.CodeValidation, "invalid target host")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return t, api.Errorf(api.CodeValidation, "invalid target host")
			}
		}
	}
	return t, nil
}
func deviceLoopback(t api.UIDeviceTarget) bool {
	if t.Host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(t.Host)
	return err == nil && ip.IsLoopback()
}
func deviceTargetAddress(t api.UIDeviceTarget) string {
	return net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
}

// reserveTCP reserves both endpoints while a return stream is still pending.
// The registry lock must be held by callers, as for the connection map.
func (f *deviceForward) reserveTCP(c net.Conn) bool {
	if f.ctx.Err() != nil || f.slots+2 > deviceMaxConnections {
		return false
	}
	f.slots += 2
	f.connections[c] = struct{}{}
	return true
}

func (f *deviceForward) close() {
	f.cancel()
	if f.listener != nil {
		_ = f.listener.Close()
	}
	for c := range f.connections {
		_ = c.Close()
	}
}
func newDeviceForward(parent context.Context, t api.UIDeviceTarget, named bool, actor board.Actor) *deviceForward {
	ctx, cancel := context.WithCancel(parent)
	owner := actor.Session
	if actor.Role == api.RoleUser {
		owner = "user"
	}
	return &deviceForward{target: t, named: named, owner: owner, ownerName: actor.Name, ctx: ctx, cancel: cancel, connections: map[net.Conn]struct{}{}}
}
func (f *deviceForward) wire() api.UIDeviceForward {
	owner := f.ownerName
	if f.named {
		owner = ""
	} else if owner == "" {
		owner = "user"
	}
	return api.UIDeviceForward{Target: f.target, Address: f.listener.Addr().String(), Owner: owner}
}
func (d *uiDevice) wire() api.UIDevice {
	out := api.UIDevice{ID: d.id, Name: d.settings.Name, PortMode: d.settings.PortMode, Terminal: d.settings.Terminal, Targets: append([]api.UIDeviceTarget{}, d.settings.Targets...), Forwards: []api.UIDeviceForward{}}
	for _, f := range d.forwards {
		out.Forwards = append(out.Forwards, f.wire())
	}
	sort.Slice(out.Forwards, func(i, j int) bool {
		return deviceTargetAddress(out.Forwards[i].Target) < deviceTargetAddress(out.Forwards[j].Target)
	})
	return out
}
func (s *Server) removeDevice(d *uiDevice) {
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	for _, f := range d.forwards {
		f.close()
	}
	for _, p := range d.pending {
		p.expire()
		if p.forward != nil {
			p.forward.close()
		}
	}
	s.endDeviceTerminalsLocked(d, "device disconnected", false)
	d.cancel()
	delete(s.devices.devices, d.id)
	close(d.done)
}

var devicePortModeRank = map[string]int{"off": 0, "manual": 1, "agents": 2}

// revokeDeviceLocked applies what a snapshot of the user takes away, whatever
// else of that snapshot is refused: the terminal, a higher port mode and named
// targets the snapshot no longer lists. named is nil when the snapshot's targets
// could not be read; the named targets then stay. The registry lock is held.
func (s *Server) revokeDeviceLocked(d *uiDevice, m api.UIDeviceMessage, named map[api.UIDeviceTarget]bool) {
	changed := false
	if d.settings.Terminal && !m.Terminal {
		s.endDeviceTerminalsLocked(d, "terminal turned off", true)
		d.settings.Terminal = false
		changed = true
	}
	if rank, ok := devicePortModeRank[m.PortMode]; ok && rank < devicePortModeRank[d.settings.PortMode] {
		d.settings.PortMode = m.PortMode
		changed = true
	}
	if named != nil {
		kept := d.settings.Targets[:0:0]
		for _, t := range d.settings.Targets {
			if named[t] {
				kept = append(kept, t)
			}
		}
		if len(kept) != len(d.settings.Targets) {
			d.settings.Targets = kept
			changed = true
		}
	}
	for t, f := range d.forwards {
		if d.settings.PortMode == "off" || f.named && !slices.Contains(d.settings.Targets, t) || d.settings.PortMode == "manual" && !f.named {
			f.close()
			delete(d.forwards, t)
			changed = true
		}
	}
	if changed {
		d.revision++
		s.expireDevicePendingLocked(d)
	}
}

// expireDevicePendingLocked ends the in-flight approvals and opens of d: they
// were evaluated against an older settings snapshot.
func (s *Server) expireDevicePendingLocked(d *uiDevice) {
	for _, p := range d.pending {
		p.expire()
		if p.forward != nil && d.forwards[p.forward.target] != p.forward {
			p.forward.close()
		}
	}
}

func (s *Server) announceDevice(d *uiDevice, m api.UIDeviceMessage) (api.UIDevice, error) {
	// A refused snapshot still revokes: the checks below only decide what the
	// snapshot adds.
	var refusal error
	named := map[api.UIDeviceTarget]bool{}
	if strings.TrimSpace(m.Name) != m.Name || m.Name == "" || len(m.Name) > 80 || strings.ContainsAny(m.Name, "\r\n\x00") {
		refusal = api.Errorf(api.CodeValidation, "device name must be 1 to 80 bytes without line breaks")
	}
	if m.PortMode == "" {
		m.PortMode = "off"
	}
	if refusal == nil && !slices.Contains([]string{"off", "manual", "agents"}, m.PortMode) {
		refusal = api.Errorf(api.CodeValidation, "port_mode must be off, manual or agents")
	}
	if refusal == nil && len(m.Targets) > deviceMaxTargets {
		refusal = api.Errorf(api.CodeValidation, "too many named targets (maximum 128)")
	}
	targetsRead := refusal == nil
	if targetsRead {
		targets := slices.Clone(m.Targets)
		for i, t := range targets {
			normalized, err := normalizeDeviceTarget(t)
			if err == nil && named[normalized] {
				err = api.Errorf(api.CodeValidation, "duplicate target")
			}
			if err != nil {
				refusal, targetsRead = err, false
				break
			}
			targets[i] = normalized
			named[normalized] = true
		}
		m.Targets = targets
	}
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	if d.ctx.Err() != nil {
		return api.UIDevice{}, api.Errorf(api.CodeUnavailable, "device disconnected")
	}
	revoking := m
	if !slices.Contains([]string{"off", "manual", "agents"}, revoking.PortMode) {
		revoking.PortMode = d.settings.PortMode
	}
	if !targetsRead {
		named = nil
	}
	s.revokeDeviceLocked(d, revoking, named)
	if refusal != nil {
		return api.UIDevice{}, refusal
	}
	for _, other := range s.devices.devices {
		if other != d && other.settings.Name == m.Name {
			return api.UIDevice{}, api.Errorf(api.CodeConflict, "device name is already connected")
		}
	}
	// Bind the complete new set before changing anything more. A bind failure
	// keeps the revocations above and releases only the tentative listeners.
	added := map[api.UIDeviceTarget]*deviceForward{}
	if m.PortMode != "off" {
		for t := range named {
			if d.forwards[t] == nil {
				f := newDeviceForward(d.ctx, t, true, board.User)
				var err error
				f.listener, err = net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					f.close()
					for _, a := range added {
						a.close()
					}
					return api.UIDevice{}, api.Errorf(api.CodeUnavailable, "cannot bind device listener")
				}
				added[t] = f
			}
		}
	}
	for t, f := range d.forwards {
		if named[t] {
			f.named = true
			f.owner = ""
			f.ownerName = ""
		}
	}
	// The user's named targets win over agent-made forwards: those give way
	// until all fit.
	if over := len(d.forwards) + len(added) - deviceMaxTargets; over > 0 {
		var agentMade []api.UIDeviceTarget
		for t, f := range d.forwards {
			if !f.named {
				agentMade = append(agentMade, t)
			}
		}
		sort.Slice(agentMade, func(i, j int) bool {
			return deviceTargetAddress(agentMade[i]) < deviceTargetAddress(agentMade[j])
		})
		for _, t := range agentMade[:min(over, len(agentMade))] {
			d.forwards[t].close()
			delete(d.forwards, t)
		}
	}
	s.expireDevicePendingLocked(d)
	d.revision++
	d.settings = m
	for t, f := range added {
		d.forwards[t] = f
		s.serveDeviceListener(d, f)
	}
	return d.wire(), nil
}

func (s *Server) selectDevice(name string) (*uiDevice, error) {
	var choices []*uiDevice
	var names []string
	for _, d := range s.devices.devices {
		if d.settings.Name == "" {
			continue
		}
		names = append(names, d.settings.Name)
		if name != "" && d.settings.Name == name {
			return d, nil
		}
		if name == "" && d.settings.PortMode != "off" {
			choices = append(choices, d)
		}
	}
	if name == "" && len(choices) == 1 {
		return choices[0], nil
	}
	sort.Strings(names)
	return nil, api.Errorf(api.CodeConflict, "select a connected device with --device; connected devices: %s", strings.Join(names, ", "))
}
func (s *Server) requestDevice(ctx context.Context, d *uiDevice, f *deviceForward, kind string) (deviceAnswer, error) {
	duration := deviceConnectTimeout
	if kind == "approve" {
		duration = deviceApprovalTimeout
	}
	wait, cancel := context.WithTimeout(f.ctx, duration)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	id := uuid.NewString()
	p := &devicePending{kind: kind, forward: f, result: make(chan deviceAnswer, 1), ctx: wait, expire: cancel}
	s.devices.mu.Lock()
	if d.ctx.Err() != nil || f.ctx.Err() != nil {
		s.devices.mu.Unlock()
		return deviceAnswer{}, api.Errorf(api.CodeUnavailable, "device or forward disconnected")
	}
	if len(d.pending) >= deviceMaxPending {
		s.devices.mu.Unlock()
		return deviceAnswer{}, api.Errorf(api.CodeUnavailable, "too many pending device requests")
	}
	d.pending[id] = p
	s.devices.mu.Unlock()
	defer func() {
		s.devices.mu.Lock()
		cancel()
		delete(d.pending, id)
		select {
		case leftover := <-p.result:
			if leftover.conn != nil {
				leftover.conn.Close()
				close(leftover.done)
			}
		default:
		}
		s.devices.mu.Unlock()
	}()
	m := api.UIDeviceMessage{Type: kind, ID: id, Target: &f.target}
	if kind == "approve" {
		m.Owner = f.ownerName
		if m.Owner == "" {
			m.Owner = "user"
		}
	}
	select {
	case d.out <- m:
	case <-wait.Done():
		return deviceAnswer{}, api.Errorf(api.CodeUnavailable, "device %s request timed out or was cancelled", kind)
	}
	select {
	case answer := <-p.result:
		if answer.reason != "" || kind == "approve" && !answer.approved {
			code := api.CodeUnavailable
			if kind == "approve" {
				code = api.CodeForbidden
			}
			return deviceAnswer{}, api.Errorf(code, "device %s refused: %s", kind, answer.reason)
		}
		return answer, nil
	case <-wait.Done():
		return deviceAnswer{}, api.Errorf(api.CodeUnavailable, "device %s request timed out or was cancelled", kind)
	}
}

func (s *Server) openDevicePort(ctx context.Context, actor board.Actor, in api.UIDevicePortRequest) (api.UIDeviceForward, error) {
	target, err := normalizeDeviceTarget(api.UIDeviceTarget{Host: in.Host, Port: in.Port})
	if err != nil {
		return api.UIDeviceForward{}, err
	}
	s.devices.mu.Lock()
	d, err := s.selectDevice(in.Device)
	if err != nil {
		s.devices.mu.Unlock()
		return api.UIDeviceForward{}, err
	}
	if d.settings.PortMode != "agents" {
		available := []string{}
		for _, t := range d.settings.Targets {
			available = append(available, deviceTargetAddress(t))
		}
		mode := d.settings.PortMode
		s.devices.mu.Unlock()
		return api.UIDeviceForward{}, api.Errorf(api.CodeForbidden, "device ports are %s; available named targets: %s", mode, strings.Join(available, ", "))
	}
	existing := d.forwards[target]
	if existing == nil && len(d.forwards) >= deviceMaxTargets {
		s.devices.mu.Unlock()
		return api.UIDeviceForward{}, api.Errorf(api.CodeUnavailable, "too many device forwards")
	}
	revision := d.revision
	// A temporary forward owns approval/probe work until publication. It cannot
	// close an existing listener if a caller cancels its idempotent open.
	parent := d.ctx
	if existing != nil {
		parent = existing.ctx
	}
	f := newDeviceForward(parent, target, false, actor)
	named := slices.Contains(d.settings.Targets, target)
	s.devices.mu.Unlock()
	defer func() {
		s.devices.mu.Lock()
		if d.forwards[target] != f {
			f.close()
		}
		s.devices.mu.Unlock()
	}()
	if !deviceLoopback(target) && !named && existing == nil {
		if _, err = s.requestDevice(ctx, d, f, "approve"); err != nil {
			return api.UIDeviceForward{}, err
		}
	}
	// Probe before acknowledging an agent open. UI rejection/dial failure is an
	// API error rather than an apparently working address that hangs on first use.
	answer, err := s.requestDevice(ctx, d, f, "connect")
	if err != nil {
		return api.UIDeviceForward{}, err
	}
	answer.conn.Close()
	close(answer.done)
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	if d.ctx.Err() != nil || d.revision != revision || ctx.Err() != nil || existing != nil && d.forwards[target] != existing {
		return api.UIDeviceForward{}, api.Errorf(api.CodeUnavailable, "device settings changed or request cancelled")
	}
	if current := d.forwards[target]; current != nil {
		return current.wire(), nil
	}
	if len(d.forwards) >= deviceMaxTargets {
		return api.UIDeviceForward{}, api.Errorf(api.CodeUnavailable, "too many device forwards")
	}
	f.listener, err = net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return api.UIDeviceForward{}, api.Errorf(api.CodeUnavailable, "cannot bind device listener")
	}
	d.forwards[target] = f
	s.serveDeviceListener(d, f)
	// The agent session may have ended while the open was on its way.
	s.wakeDeviceTerminals()
	return f.wire(), nil
}
func (s *Server) closeDevicePort(actor board.Actor, in api.UIDevicePortRequest) error {
	target, err := normalizeDeviceTarget(api.UIDeviceTarget{Host: in.Host, Port: in.Port})
	if err != nil {
		return err
	}
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	d, err := s.selectDevice(in.Device)
	if err != nil {
		return err
	}
	f := d.forwards[target]
	if f == nil {
		return api.Errorf(api.CodeNotFound, "device forward does not exist")
	}
	if f.named || actor.Role != api.RoleUser && f.owner != actor.Session {
		return api.Errorf(api.CodeForbidden, "only the creator may close an agent-created forward; named targets belong to the UI")
	}
	f.close()
	delete(d.forwards, target)
	return nil
}

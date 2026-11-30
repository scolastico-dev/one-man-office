package relayserver

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/scolastico-dev/one-man-office/internal/relayhost"
	"github.com/scolastico-dev/one-man-office/internal/relayproto"
)

// Wait for the named condition. The ticker only yields between observations;
// elapsed time never decides success, and test cancellation interrupts failure.
func awaitOIDCCondition(t *testing.T, condition func() bool) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for !condition() {
		select {
		case <-ticker.C:
		case <-t.Context().Done():
			t.Fatal("test cancelled while awaiting relay condition")
		}
	}
}

// The real local provider, relay and host exercise the complete native handoff,
// local acceptance, notification admission, private-state restart and key proof.
func TestOIDCRealHostPairingAndRestart(t *testing.T) {
	f := newProviderFixture(t)
	f.modify = func(c map[string]any) { c["exp"] = time.Now().Add(2 * time.Hour).Unix() }
	h := httptest.NewUnstartedServer(nil)
	cfg := oidcTestConfig(t, f)
	cfg.OIDC.CallbackOrigin = "http://" + h.Listener.Addr().String()
	s, err := New(cfg)
	if err != nil {
		h.Close()
		t.Fatal(err)
	}
	h.Config.Handler = s
	h.Start()
	t.Cleanup(func() { s.Close(); h.Close() })
	dir := filepath.Join(t.TempDir(), "relay")
	store, err := relayhost.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var applications, notifications atomic.Int32
	served := make(chan relayhost.Capability, 2)
	callbacks := relayhost.Callbacks{
		ServeSession: func(ctx context.Context, cap relayhost.Capability, _ relayproto.RecordIO) error {
			applications.Add(1)
			served <- cap
			<-ctx.Done()
			return ctx.Err()
		},
		PollNotifications: func(context.Context, relayhost.Device, relayproto.Poll) (relayproto.NotificationEnvelope, error) {
			notifications.Add(1)
			return relayproto.NotificationEnvelope{}, relayhost.ErrDenied
		},
	}
	manager, err := relayhost.NewManager(store, relayhost.Options{Callbacks: callbacks})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	login, err := manager.BeginConnect(t.Context(), relayhost.ConnectOptions{Origin: h.URL})
	if err != nil || login.State != "sign_in_pending" {
		t.Fatal(login, err)
	}
	// The browser only receives its URL. Handoff redemption remains in manager.
	callback := browserCallback(t, s, map[string]any{"sign_in_url": login.SignInURL, "handoff_id": "host-private-id", "handoff_secret": "host-private-secret"})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, callback)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	login, err = manager.FinishLogin(t.Context(), login.LoginID, false)
	if err != nil || !login.Enabled || login.HostID == "" {
		t.Fatal(login, err)
	}
	hostRun := make(chan struct{})
	go func() { defer close(hostRun); manager.Run(t.Context()) }()
	t.Cleanup(func() { manager.Close(); <-hostRun })
	awaitOIDCCondition(t, func() bool { return manager.Status().State == "connected" })
	state, err := store.Snapshot()
	if err != nil || state.OIDC == nil {
		t.Fatal(err)
	}
	// UI signs in independently with the same provider identity.
	uiLogin := finishSignIn(t, s)
	if uiLogin["host_id"] != state.HostID {
		t.Fatal("host/UI route mismatch")
	}
	header := bearerHeader(uiLogin["credential"].(string))
	ui := dial(t, h.URL, header)
	send(t, ui, relayproto.Control{Type: "ui.attach", HostID: state.HostID})
	attached := receive(t, ui, "ui.attached")
	sendInner := func(c *websocket.Conn, handle []byte, in relayproto.Inner) {
		t.Helper()
		raw, err := relayproto.EncodeInner(in)
		if err != nil {
			t.Fatal(err)
		}
		send(t, c, relayproto.Control{Type: "forward", Connection: handle, Payload: raw})
	}
	readInner := func(c *websocket.Conn) relayproto.Inner {
		t.Helper()
		m := receive(t, c, "forward")
		in, err := relayproto.DecodeInner(m.Payload)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	if err := manager.PairBegin(); err != nil {
		t.Fatal(err)
	}
	route := relayproto.Route{Origin: h.URL, HostID: state.HostID}
	identity, err := relayproto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pair, commit, err := relayproto.NewPairUI(route, identity, nil)
	if err != nil {
		t.Fatal(err)
	}
	sendInner(ui, attached.Connection, commit)
	reveal, err := pair.Reveal(readInner(ui))
	if err != nil {
		t.Fatal(err)
	}
	sendInner(ui, attached.Connection, reveal)
	transcript, err := pair.Transcript()
	if err != nil {
		t.Fatal(err)
	}
	ac, err := transcript.AuthContext()
	if err != nil {
		t.Fatal(err)
	}
	handshake, init, err := relayproto.NewUIHandshake(ac, identity, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer handshake.Close()
	sendInner(ui, attached.Connection, init)
	finish, proof, err := handshake.Finish(readInner(ui))
	if err != nil {
		t.Fatal(err)
	}
	defer proof.Close()
	session, err := proof.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	sendInner(ui, attached.Connection, finish)
	awaitOIDCCondition(t, func() bool { p, e := manager.PairPending(); return e == nil && p.Phase == relayproto.PairProved })
	devices, err := manager.Devices()
	if err != nil || len(devices) != 0 {
		t.Fatal("OIDC or key proof accepted an unapproved UI")
	}
	root, err := proof.NotificationRoot()
	if err != nil {
		t.Fatal(err)
	}
	uiID, _ := relayproto.Fingerprint("ui", identity.PublicKey())
	notificationContext := relayproto.NotificationContext{Route: route, HostFP: state.HostFP, UIID: uiID, PairEpoch: transcript.PairEpoch}
	poll, err := relayproto.NewPoll(notificationContext, root, bytes.Repeat([]byte{1}, 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(t.Context(), "GET", h.URL+"/notifications/"+state.HostID+"/"+uiID, nil)
	req.Header = header.Clone()
	req.Header.Set("Omo-Notification-Request", poll.RequestHeader)
	req.Header.Set("Omo-Notification-MAC", poll.RequestMAC)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 204 || applications.Load() != 0 || notifications.Load() != 0 {
		t.Fatal("sign-in/proof bypassed PIN acceptance")
	}
	pin, err := transcript.PIN()
	if err != nil {
		t.Fatal(err)
	}
	device, err := manager.PairAccept(transcript.AID, pin, nil, "phone")
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := session.Open(readInner(ui))
	if err != nil || accepted.Type != "pair.accepted" {
		t.Fatal(accepted.Type, err)
	}
	if err := manager.Validate(<-served); err != nil {
		t.Fatal(err)
	}
	// Restart host against the same relay using durable credential/key/device trust.
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	<-hostRun
	awaitOIDCCondition(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.hosts[state.HostID] == nil })
	reopened, err := relayhost.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	next, err := relayhost.NewManager(reopened, relayhost.Options{Origin: h.URL, Enabled: true, Callbacks: callbacks})
	if err != nil {
		t.Fatal(err)
	}
	nextRun := make(chan struct{})
	go func() { defer close(nextRun); next.Run(t.Context()) }()
	t.Cleanup(func() { next.Close(); <-nextRun })
	awaitOIDCCondition(t, func() bool { return next.Status().State == "connected" })
	after, _ := reopened.Snapshot()
	if !bytes.Equal(after.Seed, state.Seed) || after.HostID != state.HostID || after.HostFP != state.HostFP || len(after.Devices) != 1 {
		t.Fatal("restart changed endpoint trust")
	}
	ui2 := dial(t, h.URL, header)
	send(t, ui2, relayproto.Control{Type: "ui.attach", HostID: state.HostID})
	connection := receive(t, ui2, "ui.attached").Connection
	hostIdentity, _ := relayproto.ImportIdentity(after.Seed)
	reconnect, init, err := relayproto.NewUIHandshake(relayproto.AuthContext{Route: route, Mode: "reconnect", PKH: hostIdentity.PublicKey(), PKU: identity.PublicKey(), PairEpoch: device.PairEpoch}, identity, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reconnect.Close()
	sendInner(ui2, connection, init)
	finish, reconnected, err := reconnect.Finish(readInner(ui2))
	if err != nil {
		t.Fatal(err)
	}
	defer reconnected.Close()
	session2, err := reconnected.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session2.Close()
	sendInner(ui2, connection, finish)
	ready, err := session2.Open(readInner(ui2))
	if err != nil || ready.Type != "ready" || !bytes.Equal(ready.PairEpoch, device.PairEpoch) {
		t.Fatal("saved-key reconnect failed", err)
	}
	ack, err := session2.Seal(relayproto.PlainRecord{V: 1, Type: "ready.ack", PairEpoch: device.PairEpoch})
	if err != nil {
		t.Fatal(err)
	}
	sendInner(ui2, connection, ack)
	if err := next.Validate(<-served); err != nil {
		t.Fatal(err)
	}
}

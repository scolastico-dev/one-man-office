package relayserver

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/relayproto"
)

func bearerHeader(credential string) http.Header {
	return http.Header{"Authorization": {"Bearer " + credential}}
}

// Catches routes selected from caller host IDs, provider aliases or email,
// and replacement of an already-live registration by another signed-in host.
func TestOIDCIdentityRouting(t *testing.T) {
	f := newProviderFixture(t)
	cfg := oidcTestConfig(t, f)
	s, err := newTestOIDCServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s)
	t.Cleanup(func() { s.Close(); h.Close() })
	first := finishSignIn(t, s)
	route, ok := first["host_id"].(string)
	if !ok || route == "" || strings.Contains(route, "subject-123") {
		t.Fatal("missing opaque host_id", first)
	}
	host := dial(t, h.URL, bearerHeader(first["credential"].(string)))
	send(t, host, relayproto.Control{Type: "host.register", HostID: route})
	receive(t, host, "host.registered")
	second := finishSignIn(t, s)
	if second["host_id"] != route {
		t.Fatal("identity route changed")
	}
	loser := dial(t, h.URL, bearerHeader(second["credential"].(string)))
	send(t, loser, relayproto.Control{Type: "host.register", HostID: route})
	if m := receive(t, loser, "error"); m.Code != "id_in_use" {
		t.Fatal(m)
	}
	ui := dial(t, h.URL, bearerHeader(second["credential"].(string)))
	send(t, ui, relayproto.Control{Type: "ui.attach", HostID: route})
	attached := receive(t, ui, "ui.attached")
	if opened := receive(t, host, "ui.open"); string(opened.Connection) != string(attached.Connection) {
		t.Fatal("wrong host")
	}
	// Same verified account through another configured alias keeps the route.
	alias := cfg.OIDC.Providers[0]
	alias.ID = "alias"
	cfg.OIDC.Providers = append(cfg.OIDC.Providers, alias)
	restarted, err := newTestOIDCServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	afterRestart := finishSignIn(t, restarted, "alias")
	if afterRestart["host_id"] != route {
		t.Fatal("route changed after relay restart")
	}
	// Same email and provider, different subject, cannot select the original host.
	f.modify = func(c map[string]any) { c["sub"] = "other-subject" }
	foreign := finishSignIn(t, s)
	if foreign["host_id"] == route {
		t.Fatal("different subjects share a route")
	}
	for _, kind := range []string{"host.register", "ui.attach"} {
		c := dial(t, h.URL, bearerHeader(foreign["credential"].(string)))
		send(t, c, relayproto.Control{Type: kind, HostID: route})
		if m := receive(t, c, "error"); m.Code != "protocol_error" {
			t.Fatal("foreign route accepted", m)
		}
	}
	req := pollRequest(testContext(t), h.URL)
	req.URL.Path = "/notifications/" + route + "/" + strings.Repeat("a", 96)
	req.Header.Set("Authorization", "Bearer "+foreign["credential"].(string))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatal("foreign notification admitted", resp.StatusCode)
	}
	req.Header.Set("Authorization", "Bearer "+second["credential"].(string))
	result := startPoll(t, req)
	poll := receive(t, host, "notification.get")
	send(t, host, relayproto.Control{Type: "notification.empty", QID: poll.QID})
	checkPoll(t, result, 204, nil)
}

func TestOIDCRoutingRequiresBearer(t *testing.T) {
	f := newProviderFixture(t)
	s, err := newTestOIDCServer(oidcTestConfig(t, f))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, header := range []http.Header{nil, {"Authorization": {"Basic cmVsYXk6cGFzcw=="}}, {"Authorization": {"Bearer forged"}}, {"Authorization": {"Bearer forged", "Bearer forged"}}} {
		for _, path := range []string{"/v1/ws", "/notifications/office/device"} {
			r := httptest.NewRequest("GET", path, nil)
			r.Header = header
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != 401 || !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Bearer") {
				t.Fatal("OIDC bypass", w.Code, w.Header())
			}
		}
	}
}

// Virtual time proves admitted work ends at credential expiry without a real
// timeout as a pass condition or a live production provider.
func TestOIDCAdmissionExpiryClosesRouting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := New(Config{})
		defer s.Close()
		s.mode = ModeOIDC
		socket := newTestSocket()
		p := newPeer(socket)
		p.admission = &Admission{HostID: "office", ExpiresAt: time.Now().Add(time.Minute)}
		s.sockets[p] = true
		if code := s.bind(p, relayproto.Control{V: 1, Type: "host.register", HostID: "office"}); code != "" {
			t.Fatal(code)
		}
		<-p.out
		done := make(chan struct{})
		go func() { defer close(done); s.expireAdmission(p) }()
		synctest.Wait()
		time.Sleep(time.Minute) // virtual credential expiry
		<-done
		<-socket.closed
		if s.hosts["office"] != nil {
			t.Fatal("expired registration retained")
		}
		if s.route(p, relayproto.Control{V: 1, Type: "ui.close", Connection: make([]byte, 16)}) {
			t.Fatal("expired route writable")
		}
		if p.ctx.Err() != context.Canceled {
			t.Fatal("work not cancelled")
		}
	})
}

func TestOIDCDeadlineCheckedBeforeRouting(t *testing.T) {
	s, _ := New(Config{})
	defer s.Close()
	s.mode = ModeOIDC
	expired := newPeer(newTestSocket())
	expired.admission = &Admission{HostID: "office", ExpiresAt: time.Now()}
	defer expired.cancel()
	if code := s.bind(expired, relayproto.Control{V: 1, Type: "host.register", HostID: "office"}); code == "" {
		t.Fatal("expired admission registered before expiry worker ran")
	}
	active := newPeer(newTestSocket())
	active.admission = &Admission{HostID: "office", ExpiresAt: time.Now().Add(time.Hour)}
	s.sockets[active] = true
	if code := s.bind(active, relayproto.Control{V: 1, Type: "host.register", HostID: "office"}); code != "" {
		t.Fatal(code)
	}
	<-active.out
	// Simulate reaching the deadline before the expiry goroutine is scheduled.
	active.admission.ExpiresAt = time.Now()
	if s.route(active, relayproto.Control{V: 1, Type: "ui.close", Connection: make([]byte, 16)}) {
		t.Fatal("expired admission forwarded work")
	}
}

// A UI poll expires on its own admission deadline even if the host credential
// lasts longer. Cancellation removes the exact pending request on the host.
func TestOIDCNotificationAdmissionExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := New(Config{})
		defer s.Close()
		s.mode = ModeOIDC
		admission := Admission{HostID: "office", ExpiresAt: time.Now().Add(10 * time.Second)}
		token := strings.Repeat("A", 43)
		s.auth = &oidcService{ctx: context.Background(), cancel: func() {}, client: &http.Client{}, credentials: map[[32]byte]Admission{sha256.Sum256([]byte(token)): admission}, now: time.Now}
		h := newPeer(newTestSocket())
		h.admission = &Admission{HostID: "office", ExpiresAt: time.Now().Add(time.Hour)}
		s.sockets[h] = true
		if code := s.bind(h, relayproto.Control{V: 1, Type: "host.register", HostID: "office"}); code != "" {
			t.Fatal(code)
		}
		<-h.out
		req := pollRequest(t.Context(), "http://relay")
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		done := make(chan struct{})
		go func() { defer close(done); s.ServeHTTP(w, req) }()
		synctest.Wait()
		control, err := relayproto.DecodeControl(<-h.out)
		if err != nil || control.Type != "notification.get" {
			t.Fatal(control, err)
		}
		time.Sleep(10 * time.Second) // virtual UI credential expiry, before the 30-second poll timeout
		<-done
		cancel, err := relayproto.DecodeControl(<-h.out)
		if w.Code != 204 || err != nil || cancel.Type != "notification.cancel" || string(cancel.QID) != string(control.QID) || len(h.pending) != 0 {
			t.Fatal("expired poll retained work", w.Code, cancel, err)
		}
	})
}

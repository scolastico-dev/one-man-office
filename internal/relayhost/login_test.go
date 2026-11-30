package relayhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/relayproto"
)

// Fails if login enables before saving, loses endpoint identity, or returns
// private bearer/handoff material to the human administration projection.
func TestOIDCHostLoginPersistenceAndReuse(t *testing.T) {
	m, store := managerForTest(t)
	expires := time.Now().UTC().Add(time.Hour)
	credential := relayproto.Credential{Credential: strings.Repeat("A", 43), Admission: relayproto.Admission{Principal: relayproto.Principal{Provider: "company", Issuer: "https://issuer.example", Subject: "one"}, HostID: "account-route", ExpiresAt: expires}}
	pending := true
	starts := 0
	var origin string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/auth/providers":
			json.NewEncoder(w).Encode(relayproto.Discovery{Mode: "oidc", Providers: []relayproto.Provider{{ID: "company", Name: "Company"}}})
		case "/v1/auth/start":
			starts++
			var req map[string]string
			json.NewDecoder(r.Body).Decode(&req)
			if req["provider"] != "company" {
				t.Error("single provider not selected")
			}
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(relayproto.SignIn{SignInURL: origin + "/v1/auth/browser/state", HandoffID: "private-id", HandoffSecret: "private-secret", ExpiresAt: expires.Add(-55 * time.Minute)})
		case "/v1/auth/result":
			var req map[string]string
			json.NewDecoder(r.Body).Decode(&req)
			if req["handoff_id"] != "private-id" || req["handoff_secret"] != "private-secret" {
				t.Error("wrong handoff")
			}
			if pending {
				w.WriteHeader(202)
				json.NewEncoder(w).Encode(map[string]any{"status": "pending", "expires_at": expires.Add(-55 * time.Minute)})
				return
			}
			json.NewEncoder(w).Encode(credential)
		case "/v1/auth/credential":
			if r.Header.Get("Authorization") != "Bearer "+credential.Credential {
				t.Error("wrong credential")
			}
			json.NewEncoder(w).Encode(credential.Admission)
		default:
			t.Error("unexpected request", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer relay.Close()
	origin = relay.URL
	saved := false
	m.opts.SaveConfig = func(o string, enabled bool) error {
		v, err := store.Snapshot()
		if err != nil || v.OIDC == nil || v.OIDC.Credential != credential.Credential || v.HostID != "account-route" || o != origin || !enabled {
			t.Error("configuration enabled before private credential persisted")
		}
		saved = true
		return nil
	}
	result, err := m.BeginConnect(t.Context(), ConnectOptions{Origin: origin})
	if err != nil || result.State != "sign_in_pending" || result.LoginID == "" || result.SignInURL != origin+"/v1/auth/browser/state" || result.Enabled || saved {
		t.Fatal(result, err)
	}
	raw, _ := json.Marshal(result)
	for _, secret := range []string{"private-id", "private-secret", credential.Credential} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("private login material exposed")
		}
	}
	result, err = m.FinishLogin(t.Context(), result.LoginID, false)
	if err != nil || result.State != "sign_in_pending" {
		t.Fatal(result, err)
	}
	pending = false
	result, err = m.FinishLogin(t.Context(), result.LoginID, false)
	if err != nil || !result.Enabled || !saved || result.HostID != "account-route" {
		t.Fatal(result, err)
	}
	before, _ := store.Snapshot()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(store.dir)
	if err != nil {
		t.Fatal(err)
	}
	next, err := NewManager(reopened, Options{Origin: origin, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	after, _ := reopened.Snapshot()
	if after.OIDC == nil || after.OIDC.Credential != credential.Credential || !bytes.Equal(before.Seed, after.Seed) {
		t.Fatal("lost durable admission or host identity")
	}
	result, err = next.BeginConnect(t.Context(), ConnectOptions{Origin: origin})
	if err != nil || starts != 1 || result.HostFP != before.HostFP || !result.Enabled {
		t.Fatal("saved admission not reused", result, err)
	}
}

func TestOIDCHostProviderSelectionAndCancellation(t *testing.T) {
	m, _ := managerForTest(t)
	var origin string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/providers":
			json.NewEncoder(w).Encode(relayproto.Discovery{Mode: "oidc", Providers: []relayproto.Provider{{ID: "one", Name: "One"}, {ID: "two", Name: "Two"}}})
		case "/v1/auth/start":
			var req map[string]string
			json.NewDecoder(r.Body).Decode(&req)
			if req["provider"] != "two" {
				t.Error("wrong selection")
			}
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(relayproto.SignIn{SignInURL: origin + "/v1/auth/browser/state", HandoffID: "id", HandoffSecret: "secret", ExpiresAt: time.Now().Add(time.Minute)})
		default:
			t.Error("unexpected request", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer relay.Close()
	origin = relay.URL
	result, err := m.BeginConnect(t.Context(), ConnectOptions{Origin: origin})
	if err != nil || result.State != "provider_required" || len(result.Providers) != 2 {
		t.Fatal(result, err)
	}
	for _, o := range []ConnectOptions{{Origin: origin, Provider: "unknown"}, {Origin: origin, ClientID: "chosen"}, {Origin: origin, NewID: true}, {Origin: origin, Password: new(string)}} {
		if _, err := m.BeginConnect(t.Context(), o); err == nil {
			t.Fatal("accepted invalid OIDC options")
		}
	}
	result, err = m.BeginConnect(t.Context(), ConnectOptions{Origin: origin, Provider: "two"})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := m.FinishLogin(t.Context(), result.LoginID, true)
	if err != nil || cancelled.State != "sign_in_cancelled" || cancelled.Enabled {
		t.Fatal(cancelled, err)
	}
	if _, err := m.FinishLogin(t.Context(), result.LoginID, false); err == nil {
		t.Fatal("cancelled login revived")
	}
}

func TestLegacyPrivateStateWithoutOIDC(t *testing.T) {
	m, store := managerForTest(t)
	if err := m.Connect(ConnectOptions{Origin: "https://relay.example", ClientID: "office"}); err != nil {
		t.Fatal(err)
	}
	// The optional admission extension must not turn the original strict state
	// into corrupt state; all original required fields remain mandatory.
	reopened, err := OpenStore(filepath.Clean(store.dir))
	if err != nil {
		t.Fatal(err)
	}
	state, _ := reopened.Snapshot()
	if state.OIDC != nil || state.HostID != "office" {
		t.Fatal("legacy state changed")
	}
}

func TestOIDCInvalidCredentialRequiresAuthentication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, store := managerForTest(t)
		if err := m.Connect(ConnectOptions{Origin: "https://relay.example", ClientID: "account-route"}); err != nil {
			t.Fatal(err)
		}
		if err := store.Update(func(v *State) error {
			v.OIDC = &LoginCredential{Credential: strings.Repeat("A", 43), Principal: relayproto.Principal{Provider: "company", Issuer: "https://issuer.example", Subject: "one"}, ExpiresAt: time.Now().Add(time.Hour)}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		calls := 0
		m.opts.Dial = func(ctx context.Context, _ string, h http.Header) (*websocket.Conn, *http.Response, error) {
			calls++
			if h.Get("Authorization") != "Bearer "+strings.Repeat("A", 43) {
				t.Error("missing bearer admission")
			}
			return nil, &http.Response{StatusCode: 401}, errors.New("invalid")
		}
		done := make(chan struct{})
		go func() { defer close(done); m.Run(t.Context()) }()
		defer func() { m.Close(); <-done }()
		synctest.Wait()
		if m.Status().State != "authentication_required" || m.Status().RetrySeconds != 0 {
			t.Fatal(m.Status())
		}
		time.Sleep(2 * time.Hour) // virtual time: denied credentials must not retry
		synctest.Wait()
		if calls != 1 {
			t.Fatal("credential denial retried", calls)
		}
	})
}

type loginRoundTrip func(*http.Request) (*http.Response, error)

func (f loginRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOIDCLoginExpiryAndFailedPrivateSave(t *testing.T) {
	for _, failedSave := range []bool{false, true} {
		t.Run(fmt.Sprint(failedSave), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, store := managerForTest(t)
				expires := time.Now().Add(time.Minute)
				m.loginClient = &http.Client{Transport: loginRoundTrip(func(r *http.Request) (*http.Response, error) {
					var body string
					status := 200
					switch r.URL.Path {
					case "/v1/auth/providers":
						body = `{"mode":"oidc","providers":[{"id":"company","name":"Company"}]}`
					case "/v1/auth/start":
						status = 201
						body = fmt.Sprintf(`{"sign_in_url":"https://relay.example/v1/auth/browser/state","handoff_id":"id","handoff_secret":"secret","expires_at":%q}`, expires.Format(time.RFC3339Nano))
					case "/v1/auth/result":
						body = fmt.Sprintf(`{"credential":%q,"host_id":"account-route","principal":{"provider":"company","issuer":"https://issuer.example","subject":"one"},"expires_at":%q}`, strings.Repeat("A", 43), time.Now().Add(time.Hour).Format(time.RFC3339Nano))
					default:
						t.Error("unexpected request", r.URL.Path)
					}
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
				})}
				enabled := false
				m.opts.SaveConfig = func(string, bool) error { enabled = true; return nil }
				result, err := m.BeginConnect(t.Context(), ConnectOptions{Origin: "https://relay.example"})
				if err != nil {
					t.Fatal(err)
				}
				if failedSave {
					store.write = func(string, []byte, os.FileMode) error { return errors.New("disk failure") }
					if _, err := m.FinishLogin(t.Context(), result.LoginID, false); !errors.Is(err, ErrState) {
						t.Fatal("private save failure ignored", err)
					}
				} else {
					time.Sleep(time.Minute) // virtual handoff expiry
					result, err = m.FinishLogin(t.Context(), result.LoginID, false)
					if err != nil || result.State != "sign_in_expired" {
						t.Fatal(result, err)
					}
				}
				if enabled || m.Status().Enabled {
					t.Fatal("login enabled before durable credential")
				}
			})
		})
	}
}

func TestOIDCDiscoveryCannotDowngradeSavedAdmission(t *testing.T) {
	for _, code := range []int{404, 401, 500} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			m, store := managerForTest(t)
			if err := m.Connect(ConnectOptions{Origin: "https://relay.example", ClientID: "account-route"}); err != nil {
				t.Fatal(err)
			}
			if err := store.Update(func(v *State) error {
				v.OIDC = &LoginCredential{Credential: strings.Repeat("A", 43), Principal: relayproto.Principal{Provider: "company", Issuer: "https://issuer.example", Subject: "one"}, ExpiresAt: time.Now().Add(-time.Hour)}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			m.loginClient = &http.Client{Transport: loginRoundTrip(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: code, Header: http.Header{"WWW-Authenticate": {`Basic realm="relay"`}}, Body: io.NopCloser(strings.NewReader("private remote error"))}, nil
			})}
			if _, err := m.BeginConnect(t.Context(), ConnectOptions{Origin: "https://relay.example"}); !errors.Is(err, ErrDiscovery) {
				t.Fatal("failed discovery downgraded OIDC", err)
			}
			state, _ := store.Snapshot()
			if state.OIDC == nil || state.AdmissionSecret != "" {
				t.Fatal("OIDC credential replaced by password mode")
			}
		})
	}
}

func TestOIDCCredentialDeadlineStopsLiveHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, store := managerForTest(t)
		if err := m.Connect(ConnectOptions{Origin: "https://relay.example", ClientID: "account-route"}); err != nil {
			t.Fatal(err)
		}
		if err := store.Update(func(v *State) error {
			v.OIDC = &LoginCredential{Credential: strings.Repeat("A", 43), Principal: relayproto.Principal{Provider: "company", Issuer: "https://issuer.example", Subject: "one"}, ExpiresAt: time.Now().Add(10 * time.Second)}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		calls := 0
		m.opts.Dial = pipeDial(t, func(ctx context.Context, ws *websocket.Conn, _ net.Conn) {
			calls++
			registration := pipeRead(t, ctx, ws)
			pipeWrite(t, ctx, ws, relayproto.Control{V: 1, Type: "host.registered", HostID: registration.HostID, Registration: bytes.Repeat([]byte{1}, 16)})
			<-ctx.Done()
		})
		done := make(chan struct{})
		go func() { defer close(done); m.Run(t.Context()) }()
		defer func() { m.Close(); <-done }()
		synctest.Wait()
		if m.Status().State != "connected" {
			t.Fatal(m.Status())
		}
		time.Sleep(10 * time.Second) // virtual credential expiry
		synctest.Wait()
		if m.Status().State != "authentication_required" || m.Status().RetrySeconds != 0 {
			t.Fatal(m.Status())
		}
		time.Sleep(time.Hour) // virtual time; no retry without sign-in
		synctest.Wait()
		if calls != 1 {
			t.Fatal("expired credential retried", calls)
		}
	})
}

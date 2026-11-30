package relayserver

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var oidcFixtureTime = time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)

func newTestOIDCServer(cfg Config) (*Server, error) {
	s, err := New(cfg)
	if err == nil && s.auth != nil {
		s.auth.now = func() time.Time { return oidcFixtureTime }
	}
	return s, err
}

// A local provider with fixed signing identity; code redemption enforces the
// real OAuth client credentials, callback and PKCE challenge. No external I/O.
type providerFixture struct {
	server       *httptest.Server
	mu           sync.Mutex
	codes        map[string]url.Values
	modify       func(map[string]any)
	badSignature bool
	tokenEntered chan struct{}
	tokenRelease chan struct{}
}

func newProviderFixture(t *testing.T) *providerFixture {
	t.Helper()
	f := &providerFixture{codes: make(map[string]url.Values)}
	curve := elliptic.P256()
	x, y := curve.ScalarBaseMult([]byte{1})
	key := &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: curve, X: x, Y: y}, D: big.NewInt(1)}
	enc := base64.RawURLEncoding.EncodeToString
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": f.server.URL, "authorization_endpoint": f.server.URL + "/authorize", "token_endpoint": f.server.URL + "/token", "jwks_uri": f.server.URL + "/keys", "id_token_signing_alg_values_supported": []string{"ES256"}})
		case "/keys":
			json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "kid": "fixture", "x": enc(x.FillBytes(make([]byte, 32))), "y": enc(y.FillBytes(make([]byte, 32)))}}})
		case "/authorize":
			q := r.URL.Query()
			if q.Get("client_id") != "application" || q.Get("response_type") != "code" || q.Get("scope") != "openid" || q.Get("nonce") == "" || q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
				http.Error(w, "invalid authorization request", 400)
				return
			}
			f.mu.Lock()
			code := fmt.Sprintf("code-%d", len(f.codes)+1)
			f.codes[code] = q
			f.mu.Unlock()
			http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"state": {q.Get("state")}, "code": {code}, "iss": {f.server.URL}}.Encode(), 302)
		case "/token":
			if f.tokenEntered != nil {
				close(f.tokenEntered)
				select {
				case <-f.tokenRelease:
				case <-r.Context().Done():
					return
				}
			}
			r.ParseForm()
			clientID, secret, _ := r.BasicAuth()
			if clientID == "" {
				clientID, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
			}
			f.mu.Lock()
			q, ok := f.codes[r.Form.Get("code")]
			delete(f.codes, r.Form.Get("code"))
			f.mu.Unlock()
			challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if !ok || clientID != "application" || secret != "provider-private-secret" || r.Form.Get("redirect_uri") != q.Get("redirect_uri") || r.Form.Get("grant_type") != "authorization_code" || enc(challenge[:]) != q.Get("code_challenge") {
				http.Error(w, "invalid exchange", 400)
				return
			}
			claims := map[string]any{"iss": f.server.URL, "sub": "subject-123", "aud": "application", "exp": oidcFixtureTime.Add(2 * time.Hour).Unix(), "iat": oidcFixtureTime.Unix(), "nonce": q.Get("nonce"), "email": "irrelevant@example.com", "name": "Not an identity"}
			if f.modify != nil {
				f.modify(claims)
			}
			payload, _ := json.Marshal(claims)
			jwt := enc([]byte(`{"alg":"ES256","kid":"fixture"}`)) + "." + enc(payload)
			hash := sha256.Sum256([]byte(jwt))
			sigR, sigS, err := ecdsa.Sign(rand.Reader, key, hash[:])
			if err != nil {
				http.Error(w, "sign", 500)
				return
			}
			sig := append(sigR.FillBytes(make([]byte, 32)), sigS.FillBytes(make([]byte, 32))...)
			if f.badSignature {
				sig[0] ^= 1
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "unused-access-token", "token_type": "Bearer", "id_token": jwt + "." + enc(sig)})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func oidcTestConfig(t *testing.T, f *providerFixture) Config {
	t.Helper()
	secret := filepath.Join(t.TempDir(), "client-secret")
	if err := os.WriteFile(secret, []byte("provider-private-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return Config{PairingMode: ModeOIDC, OIDC: &OIDCConfig{CallbackOrigin: "http://127.0.0.1:8091", AllowLoopbackHTTP: true, Providers: []OIDCProvider{{ID: "company", Name: "Company", Issuer: f.server.URL, ClientID: "application", ClientSecretFile: secret}}}}
}

func authRequest(t *testing.T, s *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&b).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, path, &b)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cacheable auth response")
	}
	return w
}

func responseObject(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body.String(), err)
	}
	return v
}

func startSignIn(t *testing.T, s *Server, providers ...string) map[string]any {
	t.Helper()
	provider := "company"
	if len(providers) > 0 {
		provider = providers[0]
	}
	w := authRequest(t, s, "POST", "/v1/auth/start", map[string]string{"provider": provider})
	if w.Code != 201 {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	v := responseObject(t, w)
	for _, field := range []string{"sign_in_url", "handoff_id", "handoff_secret", "expires_at"} {
		if v[field] == nil {
			t.Fatalf("missing %s", field)
		}
	}
	return v
}

// Follow the browser leg with a cookie jar, but stop before callback dispatch so
// tests can alter its state/provider/cookie independently.
func browserCallback(t *testing.T, s *Server, start map[string]any) *http.Request {
	t.Helper()
	r, _ := browserCallbackCookies(t, s, start)
	return r
}

func browserCallbackCookies(t *testing.T, s *Server, start map[string]any) (*http.Request, []*http.Cookie) {
	t.Helper()
	u, err := url.Parse(start["sign_in_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"handoff_id", "handoff_secret"} {
		if strings.Contains(u.String(), start[field].(string)) {
			t.Fatal("private handoff in browser URL")
		}
	}
	w := authRequest(t, s, "GET", u.RequestURI(), nil)
	if w.Code != 302 {
		t.Fatalf("browser start: %d %s", w.Code, w.Body.String())
	}
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(u, w.Result().Cookies())
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(client.CloseIdleConnections)
	req, _ := http.NewRequestWithContext(t.Context(), "GET", w.Header().Get("Location"), nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 302 {
		t.Fatalf("provider: %d", resp.StatusCode)
	}
	callback, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", callback.String(), nil)
	for _, cookie := range jar.Cookies(callback) {
		r.AddCookie(cookie)
	}
	return r, w.Result().Cookies()
}

func resultRequest(start map[string]any) map[string]string {
	return map[string]string{"handoff_id": start["handoff_id"].(string), "handoff_secret": start["handoff_secret"].(string)}
}

func TestOIDCNativeSignIn(t *testing.T) {
	f := newProviderFixture(t)
	s, err := newTestOIDCServer(oidcTestConfig(t, f))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := authRequest(t, s, "GET", "/v1/auth/providers", nil)
	if w.Code != 200 {
		t.Fatalf("discovery: %d %s", w.Code, w.Body.String())
	}
	if got := w.Body.String(); strings.Contains(got, "application") || strings.Contains(got, "private-secret") || strings.Contains(got, f.server.URL) {
		t.Fatal("private provider configuration in discovery")
	}
	v := responseObject(t, w)
	if v["mode"] != "oidc" || len(v["providers"].([]any)) != 1 {
		t.Fatal(v)
	}
	start := startSignIn(t, s)
	if w := authRequest(t, s, "POST", "/v1/auth/result", resultRequest(start)); w.Code != 202 {
		t.Fatalf("pending: %d", w.Code)
	}
	callback := browserCallback(t, s, start)
	w = httptest.NewRecorder()
	s.ServeHTTP(w, callback)
	if w.Code != 200 {
		t.Fatalf("callback: %d %s", w.Code, w.Body.String())
	}
	for _, secret := range []string{start["handoff_id"].(string), start["handoff_secret"].(string), "subject-123", "provider-private-secret", "unused-access-token"} {
		if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Header().Get("Location"), secret) {
			t.Fatal("private result in browser")
		}
	}
	wrong := resultRequest(start)
	wrong["handoff_secret"] = "wrong"
	if w := authRequest(t, s, "POST", "/v1/auth/result", wrong); w.Code != 401 {
		t.Fatalf("wrong initiator: %d", w.Code)
	}
	w = authRequest(t, s, "POST", "/v1/auth/result", resultRequest(start))
	if w.Code != 200 {
		t.Fatalf("result: %d %s", w.Code, w.Body.String())
	}
	v = responseObject(t, w)
	principal := v["principal"].(map[string]any)
	if principal["issuer"] != f.server.URL || principal["subject"] != "subject-123" || principal["provider"] != "company" || len(principal) != 3 {
		t.Fatal(principal)
	}
	credential := v["credential"].(string)
	if len(credential) < 32 {
		t.Fatal("weak credential")
	}
	if w := authRequest(t, s, "POST", "/v1/auth/result", resultRequest(start)); w.Code != 401 {
		t.Fatalf("handoff replay: %d", w.Code)
	}
	w = httptest.NewRecorder()
	s.ServeHTTP(w, callback)
	if w.Code != 400 {
		t.Fatalf("callback replay: %d", w.Code)
	}
	r := httptest.NewRequest("GET", "/v1/auth/credential", nil)
	r.Header.Set("Authorization", "Bearer "+credential)
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("credential: %d %s", w.Code, w.Body.String())
	}
	for _, route := range []string{"/v1/ws", "/notifications/office/device"} {
		r := httptest.NewRequest("GET", route, nil)
		r.Header.Set("Authorization", "Bearer "+credential)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		want := 426 // WebSocket upgrade headers are absent.
		if strings.HasPrefix(route, "/notifications/") {
			want = 403
		} // Foreign identity route.
		if w.Code != want {
			t.Fatalf("OIDC route validation: %s %d want %d", route, w.Code, want)
		}
	}
}

func TestOIDCRejectsInvalidProofs(t *testing.T) {
	for _, tc := range []struct {
		name         string
		modify       func(map[string]any)
		badSignature bool
	}{
		{"issuer", func(c map[string]any) { c["iss"] = "https://other.example" }, false},
		{"audience", func(c map[string]any) { c["aud"] = "other-app" }, false},
		{"expiry", func(c map[string]any) { c["exp"] = 1 }, false},
		{"nonce", func(c map[string]any) { c["nonce"] = "other-nonce" }, false},
		{"subject", func(c map[string]any) { c["sub"] = "" }, false},
		{"authorized-party", func(c map[string]any) { c["aud"] = []string{"application", "other"}; c["azp"] = "other" }, false},
		{"signature", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProviderFixture(t)
			f.modify = tc.modify
			f.badSignature = tc.badSignature
			s, err := newTestOIDCServer(oidcTestConfig(t, f))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			start := startSignIn(t, s)
			callback := browserCallback(t, s, start)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, callback)
			if w.Code != 400 {
				t.Fatalf("accepted invalid proof: %d %s", w.Code, w.Body.String())
			}
			w = authRequest(t, s, "POST", "/v1/auth/result", resultRequest(start))
			if w.Code != 401 || strings.Contains(w.Body.String(), "subject-123") {
				t.Fatal("invalid proof produced identity")
			}
		})
	}
}

func TestOIDCBindsCallback(t *testing.T) {
	for _, kind := range []string{"state", "provider", "cookie", "issuer", "duplicate-state"} {
		t.Run(kind, func(t *testing.T) {
			f := newProviderFixture(t)
			cfg := oidcTestConfig(t, f)
			second := cfg.OIDC.Providers[0]
			second.ID = "other"
			cfg.OIDC.Providers = append(cfg.OIDC.Providers, second)
			s, err := newTestOIDCServer(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			start := startSignIn(t, s)
			callback := browserCallback(t, s, start)
			bad := callback.Clone(t.Context())
			q := bad.URL.Query()
			switch kind {
			case "state":
				q.Set("state", "wrong")
			case "provider":
				bad.URL.Path = "/v1/auth/callback/other"
			case "cookie":
				bad.Header.Del("Cookie")
			case "issuer":
				q.Set("iss", "https://other.example")
			case "duplicate-state":
				q.Add("state", q.Get("state"))
			}
			bad.URL.RawQuery = q.Encode()
			w := httptest.NewRecorder()
			s.ServeHTTP(w, bad)
			if w.Code != 400 {
				t.Fatalf("unbound callback: %d", w.Code)
			}
			w = httptest.NewRecorder()
			s.ServeHTTP(w, callback)
			if w.Code != 200 {
				t.Fatalf("mismatch spent valid flow: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAuthDiscoveryClientID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(path, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{PasswordFile: path})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := authRequest(t, s, "GET", "/v1/auth/providers", nil)
	if w.Code != 200 {
		t.Fatalf("discovery requires password: %d", w.Code)
	}
	if strings.TrimSpace(w.Body.String()) != `{"mode":"client-id","providers":[]}` {
		t.Fatal(w.Body.String())
	}
}

func finishSignIn(t *testing.T, s *Server, providers ...string) map[string]any {
	t.Helper()
	start := startSignIn(t, s, providers...)
	r := browserCallback(t, s, start)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("callback: %d %s", w.Code, w.Body.String())
	}
	w = authRequest(t, s, "POST", "/v1/auth/result", resultRequest(start))
	if w.Code != 200 {
		t.Fatalf("result: %d %s", w.Code, w.Body.String())
	}
	return responseObject(t, w)
}

func TestOIDCCredentialLifetimeAndRecovery(t *testing.T) {
	f := newProviderFixture(t)
	cfg := oidcTestConfig(t, f)
	s, err := newTestOIDCServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	result := finishSignIn(t, s)
	credential := result["credential"].(string)
	admission, err := s.Authenticate(credential)
	if err != nil || admission.Principal.Subject != "subject-123" {
		t.Fatalf("credential: %+v %v", admission, err)
	}
	if got, err := s.Authenticate(credential); err != nil || got != admission {
		t.Fatal("reconnect changed credential or expiry")
	}
	for _, bad := range []string{"", "wrong", strings.Repeat("x", 43)} {
		if _, err := s.Authenticate(bad); err == nil {
			t.Fatal("unissued credential accepted")
		}
	}
	other, err := newTestOIDCServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Authenticate(credential); err == nil {
		t.Fatal("credential survived relay instance replacement")
	}
	// Move the injected clock to the exact expiry; no wall-clock wait.
	s.auth.now = func() time.Time { return admission.ExpiresAt }
	if _, err := s.Authenticate(credential); err == nil {
		t.Fatal("credential valid at expiry")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(credential); err == nil {
		t.Fatal("credential survived Close")
	}
}

func TestOIDCCredentialCappedByProviderExpiry(t *testing.T) {
	f := newProviderFixture(t)
	expires := oidcFixtureTime.Add(20 * time.Minute)
	f.modify = func(c map[string]any) { c["exp"] = expires.Unix() }
	s, err := newTestOIDCServer(oidcTestConfig(t, f))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	result := finishSignIn(t, s)
	got, err := time.Parse(time.RFC3339Nano, result["expires_at"].(string))
	if err != nil || !got.Equal(expires) {
		t.Fatalf("credential outlives provider token: %v %v", got, err)
	}
}

func TestOIDCHandoffExpiry(t *testing.T) {
	for _, complete := range []bool{false, true} {
		t.Run(fmt.Sprint(complete), func(t *testing.T) {
			f := newProviderFixture(t)
			s, err := newTestOIDCServer(oidcTestConfig(t, f))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			start := startSignIn(t, s)
			if complete {
				r := browserCallback(t, s, start)
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				if w.Code != 200 {
					t.Fatal(w.Code)
				}
			}
			expires, err := time.Parse(time.RFC3339Nano, start["expires_at"].(string))
			if err != nil {
				t.Fatal(err)
			}
			s.auth.now = func() time.Time { return expires }
			w := authRequest(t, s, "POST", "/v1/auth/result", resultRequest(start))
			if w.Code != 401 {
				t.Fatalf("expired handoff: %d", w.Code)
			}
			u, _ := url.Parse(start["sign_in_url"].(string))
			w = authRequest(t, s, "GET", u.RequestURI(), nil)
			if w.Code != 400 {
				t.Fatalf("expired browser flow: %d", w.Code)
			}
		})
	}
}

func TestOIDCConcurrentRedemption(t *testing.T) {
	f := newProviderFixture(t)
	s, err := newTestOIDCServer(oidcTestConfig(t, f))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := startSignIn(t, s)
	r := browserCallback(t, s, start)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	ready := make(chan struct{})
	results := make(chan int, 2)
	for range 2 {
		go func() { <-ready; results <- authRequest(t, s, "POST", "/v1/auth/result", resultRequest(start)).Code }()
	}
	close(ready)
	first, second := <-results, <-results
	if !((first == 200 && second == 401) || (first == 401 && second == 200)) {
		t.Fatalf("redemption not single-use: %d %d", first, second)
	}
}

func TestOIDCPrivateRequestContract(t *testing.T) {
	f := newProviderFixture(t)
	s, err := newTestOIDCServer(oidcTestConfig(t, f))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		method, path, body, contentType, origin string
		want                                    int
	}{
		{"GET", "/v1/auth/start", "", "", "", 405},
		{"POST", "/v1/auth/start", `{"provider":"company"}`, "text/plain", "", 415},
		{"POST", "/v1/auth/start", `{"provider":"company"}`, "application/json", "https://evil.example", 403},
		{"POST", "/v1/auth/start", `{"provider":"unknown"}`, "application/json", "", 400},
		{"POST", "/v1/auth/start", `{"provider":"company","issuer":"http://evil.example"}`, "application/json", "", 400},
		{"POST", "/v1/auth/start", `{"provider":"company","redirect_uri":"https://evil.example"}`, "application/json", "", 400},
		{"POST", "/v1/auth/start", `{"provider":"company"} {}`, "application/json", "", 400},
		{"POST", "/v1/auth/start", strings.Repeat("x", 4097), "application/json", "", 400},
		{"POST", "/v1/auth/result?handoff_secret=private", `{}`, "application/json", "", 400},
		{"GET", "/v1/auth/credential?credential=private", "", "", "", 400},
		{"GET", "/v1/auth/credential", "", "", "", 401},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.contentType)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s %s: %d want %d", tc.method, tc.path, w.Code, tc.want)
		}
		if strings.Contains(w.Body.String(), "private") || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("private error or browser access")
		}
	}
}

func TestOIDCDenialConsumesCallback(t *testing.T) {
	f := newProviderFixture(t)
	s, err := newTestOIDCServer(oidcTestConfig(t, f))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := startSignIn(t, s)
	r := browserCallback(t, s, start)
	q := r.URL.Query()
	q.Del("code")
	q.Set("error", "access_denied")
	q.Set("error_description", "private provider detail")
	r.URL.RawQuery = q.Encode()
	for range 2 {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 400 || strings.Contains(w.Body.String(), "private provider detail") {
			t.Fatalf("denial: %d %s", w.Code, w.Body.String())
		}
	}
	w := authRequest(t, s, "POST", "/v1/auth/result", resultRequest(start))
	if w.Code != 401 {
		t.Fatalf("denied result: %d", w.Code)
	}
}

func TestOIDCCloseCancelsExchange(t *testing.T) {
	f := newProviderFixture(t)
	f.tokenEntered = make(chan struct{})
	f.tokenRelease = make(chan struct{})
	defer close(f.tokenRelease)
	s, err := newTestOIDCServer(oidcTestConfig(t, f))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := startSignIn(t, s)
	r := browserCallback(t, s, start)
	callbackDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { w := httptest.NewRecorder(); s.ServeHTTP(w, r); callbackDone <- w }()
	<-f.tokenEntered
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if w := <-callbackDone; w.Code != 400 {
		t.Fatalf("closed callback succeeded: %d", w.Code)
	}
	if w := authRequest(t, s, "POST", "/v1/auth/result", resultRequest(start)); w.Code != 503 {
		t.Fatalf("closed relay accepted result: %d", w.Code)
	}
}

type readSignalBody struct {
	io.ReadCloser
	once    sync.Once
	reading chan struct{}
}

func (b *readSignalBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.reading) })
	return b.ReadCloser.Read(p)
}

func TestOIDCCloseJoinsIncompleteNativeRequest(t *testing.T) {
	f := newProviderFixture(t)
	s, err := newTestOIDCServer(oidcTestConfig(t, f))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	reading, done := make(chan struct{}), make(chan struct{})
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		r.Body = &readSignalBody{ReadCloser: r.Body, reading: reading}
		s.ServeHTTP(w, r)
	}))
	defer h.Close()
	conn, err := net.Dial("tcp", h.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "POST /v1/auth/start HTTP/1.1\r\nHost: relay\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{"); err != nil {
		t.Fatal(err)
	}
	<-reading
	// Closing must interrupt the exact in-flight body read, then join it. The
	// client deliberately never finishes the request; no timed wait is involved.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	<-done
}

func TestOIDCHTTPSCookie(t *testing.T) {
	for _, origin := range []string{"https://relay.example", "HTTPS://relay.example", "hTtPs://relay.example"} {
		t.Run(origin, func(t *testing.T) {
			f := newProviderFixture(t)
			cfg := oidcTestConfig(t, f)
			cfg.OIDC.CallbackOrigin = origin
			s, err := newTestOIDCServer(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			start := startSignIn(t, s)
			callback, cookies := browserCallbackCookies(t, s, start)
			if len(cookies) != 1 || !cookies[0].Secure {
				t.Fatal("HTTPS binding cookie lacks Secure")
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, callback)
			cookies = w.Result().Cookies()
			if w.Code != 200 || len(cookies) != 1 || !cookies[0].Secure || cookies[0].MaxAge != -1 {
				t.Fatalf("HTTPS binding deletion cookie: %d %+v", w.Code, cookies)
			}
		})
	}
}

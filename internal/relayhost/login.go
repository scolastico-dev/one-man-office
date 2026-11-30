package relayhost

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/relayproto"
)

var (
	ErrLogin     = errors.New("relay sign-in failed or expired; run omo relay connect again")
	ErrDiscovery = errors.New("relay admission discovery failed; check relay availability and configuration")
	ErrProvider  = errors.New("choose a configured relay provider with --provider; client-id and password options are unavailable in OIDC mode")
)

type ConnectResult struct {
	Status
	Mode      string                `json:"mode,omitempty"`
	Providers []relayproto.Provider `json:"providers,omitempty"`
	SignInURL string                `json:"sign_in_url,omitempty"`
	LoginID   string                `json:"login_id,omitempty"`
	ExpiresAt time.Time             `json:"expires_at,omitempty"`
}

type pendingLogin struct {
	origin string
	id     string
	signIn relayproto.SignIn
}

func newLoginClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// loginJSON never returns remote bodies, URLs or transport errors which might
// contain private credentials. Redirects never forward admission to another origin.
func (m *Manager) loginJSON(ctx context.Context, origin, path, credential string, body, out any) (int, http.Header, error) {
	var b bytes.Buffer
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
		if json.NewEncoder(&b).Encode(body) != nil {
			return 0, nil, ErrLogin
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, origin+path, &b)
	if err != nil {
		return 0, nil, ErrDiscovery
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	resp, err := m.loginClient.Do(req)
	if err != nil {
		return 0, nil, ErrDiscovery
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 && resp.StatusCode != 202 {
		return resp.StatusCode, resp.Header, nil
	}
	d := json.NewDecoder(io.LimitReader(resp.Body, 64<<10))
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return 0, nil, ErrDiscovery
	}
	return resp.StatusCode, resp.Header, nil
}

func validLogin(v LoginCredential) bool {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(v.Credential)
	return err == nil && len(raw) == 32 && base64.RawURLEncoding.EncodeToString(raw) == v.Credential && v.Principal.Provider != "" && v.Principal.Issuer != "" && v.Principal.Subject != "" && len(v.Principal.Subject) <= 255 && !v.ExpiresAt.IsZero()
}

func validCredential(v relayproto.Credential, origin string) bool {
	_, err := relayproto.NewRoute(origin, v.HostID, true)
	return err == nil && validLogin(LoginCredential{Credential: v.Credential, Principal: v.Principal, ExpiresAt: v.ExpiresAt}) && time.Now().Before(v.ExpiresAt)
}

// BeginConnect discovers admission before accepting credentials or changing the
// saved route. Only a verified native handoff can select an OIDC host route.
func (m *Manager) BeginConnect(ctx context.Context, o ConnectOptions) (ConnectResult, error) {
	m.admin.Lock()
	defer m.admin.Unlock()
	route, err := relayproto.NewRoute(o.Origin, "discovery", true)
	if err != nil {
		return ConnectResult{}, ErrDiscovery
	}
	o.Origin = route.Origin
	before, err := m.store.Snapshot()
	if err != nil {
		return ConnectResult{}, err
	}
	var discovery relayproto.Discovery
	code, header, err := m.loginJSON(ctx, o.Origin, "/v1/auth/providers", "", nil, &discovery)
	if err != nil {
		return ConnectResult{}, err
	}
	legacy := code == 404 || code == 401 && strings.HasPrefix(header.Get("WWW-Authenticate"), "Basic ")
	if legacy && !(before.Origin == o.Origin && before.OIDC != nil) {
		discovery.Mode = "client-id"
	}
	if discovery.Mode == "client-id" && (code == 200 || legacy) {
		if o.Provider != "" {
			return ConnectResult{}, ErrProvider
		}
		if err := m.connectLocked(o, nil); err != nil {
			return ConnectResult{}, err
		}
		return ConnectResult{Status: m.Status(), Mode: "client-id"}, nil
	}
	if code != 200 || discovery.Mode != "oidc" || len(discovery.Providers) < 1 || len(discovery.Providers) > 16 {
		return ConnectResult{}, ErrDiscovery
	}
	if o.ClientID != "" || o.NewID || o.Password != nil {
		return ConnectResult{}, ErrProvider
	}
	// Recheck on the owning relay instance; durable state alone never authenticates.
	if before.Origin == o.Origin && before.OIDC != nil && time.Now().Before(before.OIDC.ExpiresAt) && (o.Provider == "" || o.Provider == before.OIDC.Principal.Provider) {
		var admission relayproto.Admission
		code, _, err = m.loginJSON(ctx, o.Origin, "/v1/auth/credential", before.OIDC.Credential, nil, &admission)
		if err != nil {
			return ConnectResult{}, err
		}
		if code == 200 {
			credential := relayproto.Credential{Credential: before.OIDC.Credential, Admission: admission}
			if !validCredential(credential, o.Origin) || admission.HostID != before.HostID || admission.Principal.Issuer != before.OIDC.Principal.Issuer || admission.Principal.Subject != before.OIDC.Principal.Subject {
				return ConnectResult{}, ErrLogin
			}
			if err := m.connectLocked(ConnectOptions{Origin: o.Origin, ClientID: admission.HostID}, &credential); err != nil {
				return ConnectResult{}, err
			}
			return ConnectResult{Status: m.Status(), Mode: "oidc"}, nil
		}
		if code != 401 {
			return ConnectResult{}, ErrDiscovery
		}
	}
	provider := o.Provider
	if provider == "" && len(discovery.Providers) == 1 {
		provider = discovery.Providers[0].ID
	}
	if provider == "" {
		return ConnectResult{Status: Status{State: "provider_required"}, Mode: "oidc", Providers: discovery.Providers}, nil
	}
	found := false
	for _, p := range discovery.Providers {
		if p.ID == provider {
			found = true
		}
	}
	if !found {
		return ConnectResult{}, ErrProvider
	}
	var signIn relayproto.SignIn
	code, _, err = m.loginJSON(ctx, o.Origin, "/v1/auth/start", "", struct {
		Provider string `json:"provider"`
	}{provider}, &signIn)
	if err != nil {
		return ConnectResult{}, err
	}
	if code != 201 || !strings.HasPrefix(signIn.SignInURL, o.Origin+"/v1/auth/browser/") || strings.ContainsAny(signIn.SignInURL, "\r\n\x1b") || signIn.HandoffID == "" || signIn.HandoffSecret == "" || !time.Now().Before(signIn.ExpiresAt) {
		return ConnectResult{}, ErrLogin
	}
	// Disable old work before waiting. Disconnect/restart can never finish a
	// pending sign-in; its secret lives only in this manager's memory.
	if err := m.pause(); err != nil {
		return ConnectResult{}, err
	}
	var id [16]byte
	_, _ = rand.Read(id[:])
	m.login = &pendingLogin{origin: o.Origin, id: base64.RawURLEncoding.EncodeToString(id[:]), signIn: signIn}
	m.mu.Lock()
	m.state = "sign_in_pending"
	m.mu.Unlock()
	return m.loginResult(), nil
}

func (m *Manager) loginResult() ConnectResult {
	result := ConnectResult{Status: m.Status(), Mode: "oidc"}
	if m.login != nil {
		result.SignInURL = m.login.signIn.SignInURL
		result.LoginID = m.login.id
		result.ExpiresAt = m.login.signIn.ExpiresAt
	}
	return result
}

// FinishLogin is local-human administration. It redeems once, then commits the
// credential and endpoint identity before enabling outbound admission.
func (m *Manager) FinishLogin(ctx context.Context, id string, cancel bool) (ConnectResult, error) {
	m.admin.Lock()
	defer m.admin.Unlock()
	login := m.login
	if login == nil || login.id != id {
		return ConnectResult{}, ErrLogin
	}
	if cancel || !time.Now().Before(login.signIn.ExpiresAt) {
		m.login = nil
		m.mu.Lock()
		m.state = "sign_in_expired"
		if cancel {
			m.state = "sign_in_cancelled"
		}
		m.mu.Unlock()
		return m.loginResult(), nil
	}
	var result struct {
		relayproto.Credential
		Status string `json:"status"`
	}
	code, _, err := m.loginJSON(ctx, login.origin, "/v1/auth/result", "", struct {
		ID     string `json:"handoff_id"`
		Secret string `json:"handoff_secret"`
	}{login.signIn.HandoffID, login.signIn.HandoffSecret}, &result)
	if err != nil {
		return ConnectResult{}, err
	}
	if code == 202 && result.Status == "pending" {
		return m.loginResult(), nil
	}
	m.login = nil
	if code != 200 || !validCredential(result.Credential, login.origin) {
		m.mu.Lock()
		m.state = "sign_in_failed"
		m.mu.Unlock()
		return m.loginResult(), ErrLogin
	}
	if err := m.connectLocked(ConnectOptions{Origin: login.origin, ClientID: result.HostID}, &result.Credential); err != nil {
		return ConnectResult{}, err
	}
	return ConnectResult{Status: m.Status(), Mode: "oidc"}, nil
}

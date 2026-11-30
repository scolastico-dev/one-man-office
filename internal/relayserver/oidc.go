package relayserver

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/scolastico-dev/one-man-office/internal/relayproto"
	"golang.org/x/oauth2"
)

const (
	handoffLifetime    = 5 * time.Minute
	credentialLifetime = time.Hour
	maxHandoffs        = 1024
	maxCredentials     = 4096
)

// Principal identifies a verified provider account. Only Issuer and Subject
// determine account identity; Provider is the configured presentation alias.
// Authentication alone grants no routing, endpoint trust or pairing authority.
type Principal = relayproto.Principal

// Admission binds verified relay admission to its single account route.
// Consumers must end admitted work at ExpiresAt.
type Admission = relayproto.Admission

// identityRoute uses an unambiguous, domain-separated encoding. It is stable
// across relay restarts and independent of provider aliases and mutable claims.
func identityRoute(p Principal) string {
	h := sha256.Sum256(relayproto.EncodeFields([]byte("omo-relay-v1/oidc-route"), []byte(p.Issuer), []byte(p.Subject)))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

var ErrCredential = errors.New("invalid or expired relay credential")

type configuredProvider struct {
	public   publicProvider
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	issuer   string
}

type handoff struct {
	provider  string
	state     string
	secret    [32]byte
	nonce     string
	verifier  string
	browser   [32]byte
	started   bool
	called    bool
	failed    bool
	expires   time.Time
	admission *Admission
}

type oidcService struct {
	mu          sync.Mutex
	wg          sync.WaitGroup
	closed      bool
	ctx         context.Context
	cancel      context.CancelFunc
	client      *http.Client
	origin      string
	providers   map[string]*configuredProvider
	public      []publicProvider
	handoffs    map[string]*handoff
	states      map[string]string
	credentials map[[32]byte]Admission
	now         func() time.Time
}

// NewWithContext allows startup discovery to be cancelled. The context also
// owns the service lifetime; Close cancels and joins every admitted auth request.
func NewWithContext(ctx context.Context, cfg Config) (*Server, error) {
	return newServer(ctx, cfg)
}

func newOIDC(ctx context.Context, cfg OIDCConfig) (*oidcService, error) {
	ctx, cancel := context.WithCancel(ctx)
	// validate has already checked the URL. Retain its parsed spelling so all
	// browser URLs, redirect URIs and cookie flags agree on the HTTPS scheme.
	callbackOrigin, _ := oidcURL(cfg.CallbackOrigin, cfg.AllowLoopbackHTTP)
	origin := callbackOrigin.String()
	transport := &http.Transport{MaxIdleConns: 16, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 8, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 10 * time.Second}
	a := &oidcService{ctx: ctx, cancel: cancel, origin: origin, providers: make(map[string]*configuredProvider), public: []publicProvider{}, handoffs: make(map[string]*handoff), states: make(map[string]string), credentials: make(map[[32]byte]Admission), now: time.Now}
	a.client = &http.Client{Transport: oidcTransport{base: transport, allowHTTP: cfg.AllowLoopbackHTTP}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, p := range cfg.Providers {
		secret, err := readOIDCSecret(p.ClientSecretFile)
		if err != nil {
			a.close()
			return nil, err
		}
		discoveryCtx, stop := context.WithTimeout(oidc.ClientContext(ctx, a.client), 10*time.Second)
		provider, err := oidc.NewProvider(discoveryCtx, p.Issuer)
		stop()
		if err != nil {
			a.close()
			return nil, errors.New("OIDC provider discovery failed")
		}
		var metadata struct {
			Issuer     string   `json:"issuer"`
			AuthURL    string   `json:"authorization_endpoint"`
			TokenURL   string   `json:"token_endpoint"`
			KeysURL    string   `json:"jwks_uri"`
			Algorithms []string `json:"id_token_signing_alg_values_supported"`
		}
		if provider.Claims(&metadata) != nil || metadata.Issuer != p.Issuer {
			a.close()
			return nil, errors.New("invalid OIDC provider metadata")
		}
		for _, raw := range []string{metadata.AuthURL, metadata.TokenURL, metadata.KeysURL} {
			if _, err := oidcURL(raw, cfg.AllowLoopbackHTTP); err != nil {
				a.close()
				return nil, errors.New("invalid OIDC provider endpoints")
			}
		}
		var algorithms []string
		for _, alg := range metadata.Algorithms {
			switch alg {
			case "RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "PS256", "PS384", "PS512", "EdDSA":
				algorithms = append(algorithms, alg)
			}
		}
		if len(algorithms) == 0 {
			a.close()
			return nil, errors.New("OIDC provider requires asymmetric token signatures")
		}
		cp := &configuredProvider{public: publicProvider{ID: p.ID, Name: p.Name}, issuer: p.Issuer, oauth: oauth2.Config{ClientID: p.ClientID, ClientSecret: secret, RedirectURL: origin + "/v1/auth/callback/" + p.ID, Scopes: []string{oidc.ScopeOpenID}, Endpoint: provider.Endpoint()}}
		// A synchronous KeySet keeps verification work in the callback's lifetime;
		// remote-key background refresh must not outlive relay Close.
		cp.verifier = oidc.NewVerifier(p.Issuer, providerKeys{url: metadata.KeysURL, client: a.client}, &oidc.Config{ClientID: p.ClientID, SupportedSigningAlgs: algorithms, Now: func() time.Time { return a.now() }})
		a.providers[p.ID] = cp
		a.public = append(a.public, cp.public)
	}
	return a, nil
}

func readOIDCSecret(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot read OIDC client secret file")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("OIDC client secret file must be regular")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	secret := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if err != nil || len(b) > 4096 || secret == "" || strings.ContainsAny(secret, "\r\n\x00") {
		return "", errors.New("invalid OIDC client secret file")
	}
	return secret, nil
}

// oidcTransport enforces the configured HTTPS/development policy on every
// discovery, token and JWKS request. Responses and redirect chains are bounded.
type oidcTransport struct {
	base      *http.Transport
	allowHTTP bool
}

func (t oidcTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, err := oidcURL(r.URL.String(), t.allowHTTP); err != nil {
		return nil, err
	}
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = http.MaxBytesReader(nil, resp.Body, 1<<20)
	return resp, nil
}
func (t oidcTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }

type providerKeys struct {
	url    string
	client *http.Client
}

func (k providerKeys) VerifySignature(ctx context.Context, raw string) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, "GET", k.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := k.client.Do(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("provider key retrieval failed")
	}
	var keys jose.JSONWebKeySet
	if err := json.NewDecoder(resp.Body).Decode(&keys); err != nil {
		return nil, err
	}
	if len(keys.Keys) > 128 {
		return nil, errors.New("provider key set too large")
	}
	var public []crypto.PublicKey
	for _, key := range keys.Keys {
		if key.IsPublic() && (key.Use == "" || key.Use == "sig") {
			public = append(public, key.Key)
		}
	}
	return (&oidc.StaticKeySet{PublicKeys: public}).VerifySignature(ctx, raw)
}

func randomToken() string {
	var b [32]byte
	// crypto/rand.Read either fills the buffer or terminates the process.
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (a *oidcService) purgeLocked() {
	now := a.now()
	for id, h := range a.handoffs {
		if !now.Before(h.expires) {
			delete(a.states, h.state)
			delete(a.handoffs, id)
		}
	}
	for key, v := range a.credentials {
		if !now.Before(v.ExpiresAt) {
			delete(a.credentials, key)
		}
	}
}

// Authenticate validates the private bearer credential on this relay instance.
// Reconnect may reuse an unexpired credential; restart, Close or expiry requires
// a fresh browser sign-in. No refresh/provider tokens leave this service.
func (s *Server) Authenticate(credential string) (Admission, error) {
	if s.auth == nil || len(credential) != 43 {
		return Admission{}, ErrCredential
	}
	a := s.auth
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgeLocked()
	v, ok := a.credentials[sha256.Sum256([]byte(credential))]
	if !ok || a.closed || a.ctx.Err() != nil {
		return Admission{}, ErrCredential
	}
	return v, nil
}

func (a *oidcService) begin(w http.ResponseWriter, r *http.Request) (*http.Request, func(), bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.ctx.Err() != nil {
		return r, nil, false
	}
	a.wg.Add(1)
	ctx, cancel := context.WithCancel(r.Context())
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(10 * time.Second))
	_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
	interrupted := make(chan struct{})
	stop := context.AfterFunc(a.ctx, func() {
		defer close(interrupted)
		cancel()
		// Cancelling a request context alone cannot interrupt net/http's body
		// reader or a blocked response write. Advance their socket deadlines.
		_ = controller.SetReadDeadline(time.Now())
		_ = controller.SetWriteDeadline(time.Now())
	})
	return r.WithContext(oidc.ClientContext(ctx, a.client)), func() {
		if !stop() {
			<-interrupted
		}
		cancel()
		a.wg.Done()
	}, true
}

func (a *oidcService) close() {
	// Interrupt I/O before acquiring mu: a response may still hold that lock.
	a.cancel()
	a.mu.Lock()
	a.closed = true
	clear(a.handoffs)
	clear(a.states)
	clear(a.credentials)
	a.mu.Unlock()
	a.wg.Wait()
	a.client.CloseIdleConnections()
}

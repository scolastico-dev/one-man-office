package relayserver

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type publicProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func authJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func authError(w http.ResponseWriter, status int) {
	authJSON(w, status, struct {
		Error string `json:"error"`
	}{http.StatusText(status)})
}

func authMethod(w http.ResponseWriter, r *http.Request, want string) bool {
	if r.Method == want {
		return true
	}
	w.Header().Set("Allow", want)
	authError(w, 405)
	return false
}

func authBody(w http.ResponseWriter, r *http.Request, v any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		authError(w, 415)
		return false
	}
	// These endpoints are native-only. No CORS or ambient browser credentials.
	if _, ok := r.Header["Origin"]; ok {
		authError(w, 403)
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		authError(w, 400)
		return false
	}
	return true
}

func (s *Server) serveAuth(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/v1/auth/") {
		return false
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	if r.URL.Path == "/v1/auth/providers" {
		if !authMethod(w, r, "GET") {
			return true
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			authError(w, 400)
			return true
		}
		providers := []publicProvider{}
		if s.auth != nil {
			providers = s.auth.public
		}
		authJSON(w, 200, struct {
			Mode      string           `json:"mode"`
			Providers []publicProvider `json:"providers"`
		}{s.mode, providers})
		return true
	}
	if s.auth == nil {
		authError(w, 404)
		return true
	}
	a := s.auth
	r, done, ok := a.begin(w, r)
	if !ok {
		authError(w, 503)
		return true
	}
	defer done()
	callback := strings.HasPrefix(r.URL.Path, "/v1/auth/callback/")
	if !callback && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		authError(w, 400)
		return true
	}
	switch {
	case r.URL.Path == "/v1/auth/start":
		if authMethod(w, r, "POST") {
			a.start(w, r)
		}
	case strings.HasPrefix(r.URL.Path, "/v1/auth/browser/"):
		if authMethod(w, r, "GET") {
			a.browser(w, r)
		}
	case callback:
		if authMethod(w, r, "GET") {
			a.callback(w, r)
		}
	case r.URL.Path == "/v1/auth/result":
		if authMethod(w, r, "POST") {
			a.result(w, r)
		}
	case r.URL.Path == "/v1/auth/credential":
		if !authMethod(w, r, "GET") {
			break
		}
		if _, ok := r.Header["Origin"]; ok {
			authError(w, 403)
			break
		}
		header := r.Header.Values("Authorization")
		if len(header) != 1 || !strings.HasPrefix(header[0], "Bearer ") {
			authError(w, 401)
			break
		}
		admission, err := s.Authenticate(strings.TrimPrefix(header[0], "Bearer "))
		if err != nil {
			authError(w, 401)
			break
		}
		authJSON(w, 200, admission)
	default:
		authError(w, 404)
	}
	return true
}

func (a *oidcService) start(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
	}
	if !authBody(w, r, &req) {
		return
	}
	if a.providers[req.Provider] == nil {
		authError(w, 400)
		return
	}
	id, secret, state := randomToken(), randomToken(), randomToken()
	h := &handoff{provider: req.Provider, state: state, secret: sha256.Sum256([]byte(secret)), nonce: randomToken(), verifier: oauth2.GenerateVerifier(), expires: a.now().Add(handoffLifetime)}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgeLocked()
	if a.closed || a.ctx.Err() != nil {
		authError(w, 503)
		return
	}
	if len(a.handoffs) >= maxHandoffs {
		authError(w, 503)
		return
	}
	a.handoffs[id] = h
	a.states[state] = id
	authJSON(w, 201, struct {
		SignInURL     string    `json:"sign_in_url"`
		HandoffID     string    `json:"handoff_id"`
		HandoffSecret string    `json:"handoff_secret"`
		ExpiresAt     time.Time `json:"expires_at"`
	}{a.origin + "/v1/auth/browser/" + state, id, secret, h.expires})
}

func (a *oidcService) browser(w http.ResponseWriter, r *http.Request) {
	state := strings.TrimPrefix(r.URL.Path, "/v1/auth/browser/")
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgeLocked()
	h := a.handoffs[a.states[state]]
	if h == nil || h.started || a.closed {
		authError(w, 400)
		return
	}
	h.started = true
	browser := randomToken()
	h.browser = sha256.Sum256([]byte(browser))
	p := a.providers[h.provider]
	http.SetCookie(w, &http.Cookie{Name: "omo-oidc-" + state, Value: browser, Path: "/v1/auth/callback/" + h.provider, HttpOnly: true, Secure: strings.HasPrefix(a.origin, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: int(handoffLifetime / time.Second)})
	location := p.oauth.AuthCodeURL(state, oidc.Nonce(h.nonce), oauth2.S256ChallengeOption(h.verifier))
	http.Redirect(w, r, location, http.StatusFound)
}

func (a *oidcService) callback(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.RawQuery) > 16<<10 {
		authError(w, 400)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		authError(w, 400)
		return
	}
	for _, key := range []string{"state", "code", "iss", "error"} {
		if len(query[key]) > 1 {
			authError(w, 400)
			return
		}
	}
	state := query.Get("state")
	provider := strings.TrimPrefix(r.URL.Path, "/v1/auth/callback/")
	cookie, err := r.Cookie("omo-oidc-" + state)
	if err != nil {
		authError(w, 400)
		return
	}
	binding := sha256.Sum256([]byte(cookie.Value))
	a.mu.Lock()
	a.purgeLocked()
	id := a.states[state]
	h := a.handoffs[id]
	p := a.providers[provider]
	if h == nil || p == nil || h.provider != provider || !h.started || h.called || subtle.ConstantTimeCompare(binding[:], h.browser[:]) != 1 || a.closed || (query.Has("iss") && query.Get("iss") != p.issuer) {
		a.mu.Unlock()
		authError(w, 400)
		return
	}
	h.called = true
	// Consume before the exchange, including denial/failure, so a callback can
	// never be processed twice while another exchange is in flight.
	delete(a.states, state)
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "omo-oidc-" + state, Value: "", Path: "/v1/auth/callback/" + provider, HttpOnly: true, Secure: strings.HasPrefix(a.origin, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: -1})
	var admission *Admission
	if query.Get("code") != "" && !query.Has("error") {
		token, err := p.oauth.Exchange(r.Context(), query.Get("code"), oauth2.VerifierOption(h.verifier))
		if err == nil {
			raw, _ := token.Extra("id_token").(string)
			verified, err := p.verifier.Verify(r.Context(), raw)
			if err == nil {
				var claims struct {
					AuthorizedParty string `json:"azp"`
				}
				if verified.Claims(&claims) == nil && verified.Issuer == p.issuer && verified.Subject != "" && len(verified.Subject) <= 255 && verified.Nonce == h.nonce && a.now().Before(verified.Expiry) &&
					(claims.AuthorizedParty == "" || claims.AuthorizedParty == p.oauth.ClientID) && (len(verified.Audience) <= 1 || claims.AuthorizedParty == p.oauth.ClientID) {
					expires := a.now().Add(credentialLifetime)
					if verified.Expiry.Before(expires) {
						expires = verified.Expiry
					}
					principal := Principal{Provider: provider, Issuer: verified.Issuer, Subject: verified.Subject}
					admission = &Admission{Principal: principal, HostID: identityRoute(principal), ExpiresAt: expires}
				}
			}
		}
	}
	a.mu.Lock()
	valid := !a.closed && a.ctx.Err() == nil && r.Context().Err() == nil && a.handoffs[id] == h && a.now().Before(h.expires)
	if valid {
		h.admission = admission
		h.failed = admission == nil
	}
	a.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if !valid || admission == nil {
		w.WriteHeader(400)
		_, _ = io.WriteString(w, "Sign-in failed. Start again in omo.\n")
		return
	}
	_, _ = io.WriteString(w, "Sign-in complete. Return to omo.\n")
}

func (a *oidcService) result(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"handoff_id"`
		Secret string `json:"handoff_secret"`
	}
	if !authBody(w, r, &req) {
		return
	}
	secret := sha256.Sum256([]byte(req.Secret))
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purgeLocked()
	h := a.handoffs[req.ID]
	if h == nil || a.closed || subtle.ConstantTimeCompare(secret[:], h.secret[:]) != 1 {
		authError(w, 401)
		return
	}
	if h.failed {
		delete(a.handoffs, req.ID)
		delete(a.states, h.state)
		authError(w, 401)
		return
	}
	if h.admission == nil {
		authJSON(w, 202, struct {
			Status    string    `json:"status"`
			ExpiresAt time.Time `json:"expires_at"`
		}{"pending", h.expires})
		return
	}
	if !a.now().Before(h.admission.ExpiresAt) {
		delete(a.handoffs, req.ID)
		authError(w, 401)
		return
	}
	if len(a.credentials) >= maxCredentials {
		authError(w, 503)
		return
	}
	credential := randomToken()
	a.credentials[sha256.Sum256([]byte(credential))] = *h.admission
	delete(a.handoffs, req.ID)
	delete(a.states, h.state)
	authJSON(w, 200, struct {
		Credential string `json:"credential"`
		Admission
	}{credential, *h.admission})
}

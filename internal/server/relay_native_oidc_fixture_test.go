package server

// The provider is local and deterministic in behavior. Real code/PKCE, browser
// cookies, ES256 verification and the production relay auth service stay intact.
import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/relayserver"
)

type nativeOIDCProvider struct {
	server  *httptest.Server
	mu      sync.Mutex
	codes   map[string]url.Values
	subject string
	denied  bool
	next    int
}

func newNativeOIDCProvider(t *testing.T) *nativeOIDCProvider {
	t.Helper()
	f := &nativeOIDCProvider{codes: make(map[string]url.Values), subject: "alice"}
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
			json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "kid": "native", "x": enc(x.FillBytes(make([]byte, 32))), "y": enc(y.FillBytes(make([]byte, 32)))}}})
		case "/authorize":
			q := r.URL.Query()
			if q.Get("client_id") != "native-application" || q.Get("response_type") != "code" || q.Get("scope") != "openid" || q.Get("nonce") == "" || q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
				http.Error(w, "invalid authorization", 400)
				return
			}
			f.mu.Lock()
			f.next++
			code := fmt.Sprintf("native-%d", f.next)
			q.Set("fixture_subject", f.subject)
			f.codes[code] = q
			denied := f.denied
			f.mu.Unlock()
			params := url.Values{"state": {q.Get("state")}, "code": {code}, "iss": {f.server.URL}}
			if denied {
				params.Del("code")
				params.Set("error", "access_denied")
			}
			http.Redirect(w, r, q.Get("redirect_uri")+"?"+params.Encode(), 302)
		case "/token":
			r.ParseForm()
			client, secret, _ := r.BasicAuth()
			if client == "" {
				client = r.Form.Get("client_id")
				secret = r.Form.Get("client_secret")
			}
			f.mu.Lock()
			q, ok := f.codes[r.Form.Get("code")]
			delete(f.codes, r.Form.Get("code"))
			f.mu.Unlock()
			challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if !ok || client != "native-application" || secret != "native-provider-secret" || r.Form.Get("redirect_uri") != q.Get("redirect_uri") || r.Form.Get("grant_type") != "authorization_code" || enc(challenge[:]) != q.Get("code_challenge") {
				http.Error(w, "invalid code/PKCE", 400)
				return
			}
			now := time.Now()
			payload, _ := json.Marshal(map[string]any{"iss": f.server.URL, "sub": q.Get("fixture_subject"), "aud": "native-application", "iat": now.Unix(), "exp": now.Add(2 * time.Hour).Unix(), "nonce": q.Get("nonce")})
			jwt := enc([]byte(`{"alg":"ES256","kid":"native"}`)) + "." + enc(payload)
			hash := sha256.Sum256([]byte(jwt))
			a, b, err := ecdsa.Sign(rand.Reader, key, hash[:])
			if err != nil {
				http.Error(w, "sign failed", 500)
				return
			}
			signature := append(a.FillBytes(make([]byte, 32)), b.FillBytes(make([]byte, 32))...)
			json.NewEncoder(w).Encode(map[string]any{"access_token": "unused", "token_type": "Bearer", "id_token": jwt + "." + enc(signature)})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}
func (f *nativeOIDCProvider) config(t *testing.T, origin string) relayserver.Config {
	t.Helper()
	secret := filepath.Join(t.TempDir(), "oidc-client-secret")
	if err := os.WriteFile(secret, []byte("native-provider-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	return relayserver.Config{PairingMode: relayserver.ModeOIDC, OIDC: &relayserver.OIDCConfig{CallbackOrigin: origin, AllowLoopbackHTTP: true, Providers: []relayserver.OIDCProvider{{ID: "company", Name: "Company sign-in", Issuer: f.server.URL, ClientID: "native-application", ClientSecretFile: secret}}}}
}
func (f *nativeOIDCProvider) browser(address, subject string, denied bool) error {
	f.mu.Lock()
	f.subject = subject
	f.denied = denied
	f.mu.Unlock()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	response, err := browser.Get(address)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(io.Discard, response.Body)
	if response.StatusCode != 200 && !denied {
		return fmt.Errorf("browser returned HTTP %d", response.StatusCode)
	}
	return err
}

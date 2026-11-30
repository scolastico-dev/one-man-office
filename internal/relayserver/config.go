// Package relayserver routes opaque relay protocol messages without omo state.
package relayserver

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/scolastico-dev/one-man-office/internal/relayproto"
	"github.com/scolastico-dev/one-man-office/internal/textsafe"
)

// Config contains only relay listener and admission settings. PasswordFile can
// point at a Docker secret; its contents never enter endpoint messages.
type Config struct {
	ListenAddr   string
	PasswordFile string
	PairingMode  string
	OIDC         *OIDCConfig
}

const (
	ModeClientID = "client-id"
	ModeOIDC     = "oidc"
)

// OIDCConfig is operator-owned. No request may override these destinations.
type OIDCConfig struct {
	CallbackOrigin    string         `json:"callback_origin"`
	AllowLoopbackHTTP bool           `json:"allow_loopback_http"`
	Providers         []OIDCProvider `json:"providers"`
}

type OIDCProvider struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Issuer           string `json:"issuer"`
	ClientID         string `json:"client_id"`
	ClientSecretFile string `json:"client_secret_file"`
}

// LoadOIDCConfig reads one bounded, strict JSON document. Errors deliberately
// omit file contents, paths, provider responses and parser diagnostics.
func LoadOIDCConfig(path string) (*OIDCConfig, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot read OIDC configuration")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return nil, errors.New("invalid OIDC configuration file")
	}
	b, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil || len(b) > 64<<10 {
		return nil, errors.New("invalid OIDC configuration file")
	}
	var cfg *OIDCConfig
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if d.Decode(&cfg) != nil || cfg == nil || d.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid OIDC configuration JSON")
	}
	return cfg, nil
}

var providerID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func (cfg Config) validate() (string, error) {
	mode := cfg.PairingMode
	if mode == "" {
		mode = ModeClientID
	}
	if mode != ModeClientID && mode != ModeOIDC {
		return "", errors.New("invalid relay pairing mode (use client-id or oidc)")
	}
	if mode == ModeClientID {
		if cfg.OIDC != nil {
			return "", errors.New("OIDC configuration requires oidc pairing mode")
		}
		return mode, nil
	}
	if cfg.PasswordFile != "" {
		return "", errors.New("OIDC admission cannot use a server password")
	}
	if cfg.OIDC == nil {
		return "", errors.New("oidc pairing mode requires OIDC configuration")
	}
	o := cfg.OIDC
	u, err := oidcURL(o.CallbackOrigin, o.AllowLoopbackHTTP)
	if err != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery {
		return "", errors.New("invalid OIDC callback origin")
	}
	if len(o.Providers) == 0 || len(o.Providers) > 16 {
		return "", errors.New("OIDC configuration requires 1 to 16 providers")
	}
	seen := make(map[string]bool)
	for _, p := range o.Providers {
		if !providerID.MatchString(p.ID) || seen[p.ID] {
			return "", errors.New("OIDC provider ids must be unique lowercase names (at most 32 bytes)")
		}
		seen[p.ID] = true
		if !publicName(p.Name) || len(p.ClientID) == 0 || len(p.ClientID) > 1024 || strings.ContainsAny(p.ClientID, "\r\n\x00") || p.ClientSecretFile == "" {
			return "", errors.New("OIDC provider requires a display name, client id and client secret file")
		}
		u, err := oidcURL(p.Issuer, o.AllowLoopbackHTTP)
		if err != nil || u.RawQuery != "" || u.ForceQuery {
			return "", errors.New("invalid OIDC provider issuer")
		}
	}
	return mode, nil
}

func publicName(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 128 && utf8.ValidString(s) && strings.IndexFunc(s, textsafe.IsHidden) < 0
}

func oidcURL(raw string, allowHTTP bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.Contains(raw, "#") || u.Opaque != "" {
		return nil, errors.New("invalid OIDC URL")
	}
	if _, err := relayproto.NewRoute(u.Scheme+"://"+u.Host, "oidc", allowHTTP); err != nil {
		return nil, errors.New("OIDC requires HTTPS (explicit loopback HTTP is for development)")
	}
	return u, nil
}

func passwordHash(path string) ([32]byte, bool, error) {
	if path == "" {
		return [32]byte{}, false, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return [32]byte{}, false, errors.New("cannot read relay password file")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return [32]byte{}, false, errors.New("relay password file must be regular")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	secret := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if err != nil || len(b) > 4096 || secret == "" || strings.ContainsAny(secret, "\r\n\x00") {
		return [32]byte{}, false, errors.New("invalid relay password file")
	}
	return sha256.Sum256([]byte(secret)), true, nil
}

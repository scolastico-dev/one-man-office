package relayserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPasswordFileValidation(t *testing.T) {
	for _, secret := range []string{"", "\n", "one\ntwo", "one\x00two", strings.Repeat("a", 4097)} {
		path := filepath.Join(t.TempDir(), "password")
		if err := os.WriteFile(path, []byte(secret), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := New(Config{PasswordFile: path}); err == nil {
			t.Fatal("accepted invalid password file")
		}
	}
	for _, path := range []string{filepath.Join(t.TempDir(), "missing"), t.TempDir()} {
		if _, err := New(Config{PasswordFile: path}); err == nil {
			t.Fatal("accepted unreadable password file")
		}
	}
}

func TestAdmissionBeforeDispatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(path, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	s, _ := New(Config{PasswordFile: path})
	defer s.Close()
	for _, route := range []string{"/v1/ws", "/notifications/office/" + strings.Repeat("a", 96)} {
		for _, credentials := range [][2]string{{"wrong-user", "secret"}, {"relay", "wrong"}} {
			r := httptest.NewRequest("GET", route, nil)
			r.SetBasicAuth(credentials[0], credentials[1])
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Fatal(w.Code)
			}
		}
	}
}

func TestOIDCConfigurationValidation(t *testing.T) {
	f := newProviderFixture(t)
	for _, tc := range []struct {
		name   string
		change func(*Config)
	}{
		{"mode", func(c *Config) { c.PairingMode = "invalid-secret-mode" }},
		{"missing-config", func(c *Config) { c.OIDC = nil }},
		{"password-conflict", func(c *Config) { c.PasswordFile = "private-password-file" }},
		{"client-id-conflict", func(c *Config) { c.PairingMode = ModeClientID }},
		{"callback-path", func(c *Config) { c.OIDC.CallbackOrigin += "/path" }},
		{"callback-userinfo", func(c *Config) { c.OIDC.CallbackOrigin = "https://private:password@relay.example" }},
		{"callback-query", func(c *Config) { c.OIDC.CallbackOrigin = "https://relay.example?secret=private" }},
		{"callback-http", func(c *Config) { c.OIDC.CallbackOrigin = "http://relay.example" }},
		{"callback-port", func(c *Config) { c.OIDC.CallbackOrigin = "https://relay.example:0" }},
		{"issuer-http", func(c *Config) { c.OIDC.Providers[0].Issuer = "http://provider.example" }},
		{"issuer-query", func(c *Config) { c.OIDC.Providers[0].Issuer = "https://provider.example?secret=private" }},
		{"implicit-loopback", func(c *Config) { c.OIDC.AllowLoopbackHTTP = false }},
		{"no-providers", func(c *Config) { c.OIDC.Providers = nil }},
		{"duplicate-id", func(c *Config) { c.OIDC.Providers = append(c.OIDC.Providers, c.OIDC.Providers[0]) }},
		{"provider-id", func(c *Config) { c.OIDC.Providers[0].ID = "../private" }},
		{"name-control", func(c *Config) { c.OIDC.Providers[0].Name = "Private\x1bName" }},
		{"missing-client", func(c *Config) { c.OIDC.Providers[0].ClientID = "" }},
		{"missing-secret", func(c *Config) { c.OIDC.Providers[0].ClientSecretFile = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := oidcTestConfig(t, f)
			tc.change(&cfg)
			s, err := New(cfg)
			if err == nil {
				s.Close()
				t.Fatal("accepted invalid OIDC configuration")
			}
			for _, secret := range []string{"private", "password@", "invalid-secret-mode"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("configuration leaked in error: %v", err)
				}
			}
		})
	}
}

func TestLoadOIDCConfiguration(t *testing.T) {
	for _, body := range []string{`null`, `{"client_secret":"provider-private-secret"}`, `{"providers":[{"unknown":"private"}]}`, `{} {}`, strings.Repeat(" ", 65537)} {
		path := filepath.Join(t.TempDir(), "oidc.json")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOIDCConfig(path); err == nil || strings.Contains(err.Error(), "provider-private-secret") {
			t.Fatalf("invalid configuration: %v", err)
		}
	}
	path := filepath.Join(t.TempDir(), "oidc.json")
	if err := os.WriteFile(path, []byte(`{"callback_origin":"https://relay.example","providers":[{"id":"company","name":"Company","issuer":"https://issuer.example/realm","client_id":"application","client_secret_file":"/run/secrets/client"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadOIDCConfig(path)
	if err != nil || cfg.CallbackOrigin != "https://relay.example" || len(cfg.Providers) != 1 {
		t.Fatalf("valid config: %+v %v", cfg, err)
	}
}

func TestOIDCSecretFiles(t *testing.T) {
	f := newProviderFixture(t)
	for _, secret := range []string{"", "\n", "private\nsecret", "private\x00secret", strings.Repeat("p", 4097)} {
		cfg := oidcTestConfig(t, f)
		if err := os.WriteFile(cfg.OIDC.Providers[0].ClientSecretFile, []byte(secret), 0600); err != nil {
			t.Fatal(err)
		}
		if s, err := New(cfg); err == nil {
			s.Close()
			t.Fatal("invalid provider secret accepted")
		}
	}
	for _, path := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
		cfg := oidcTestConfig(t, f)
		cfg.OIDC.Providers[0].ClientSecretFile = path
		if s, err := New(cfg); err == nil {
			s.Close()
			t.Fatal("non-regular or missing provider secret accepted")
		}
	}
}

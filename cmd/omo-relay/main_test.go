package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandOptions(t *testing.T) {
	for _, args := range [][]string{{"-unknown"}, {"unexpected"}, {"-password-file", "missing-secret-file"}} {
		if err := run(context.Background(), args, &bytes.Buffer{}); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-version"}, &out); err != nil || !strings.Contains(out.String(), "omo-relay ") {
		t.Fatalf("version: %q %v", out.String(), err)
	}
}

type commandReadyOutput chan string

func (o commandReadyOutput) Write(b []byte) (int, error) {
	o <- string(b)
	return len(b), nil
}

func TestOIDCCommandServe(t *testing.T) {
	var provider *httptest.Server
	provider = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": provider.URL, "authorization_endpoint": provider.URL + "/authorize",
			"token_endpoint": provider.URL + "/token", "jwks_uri": provider.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"ES256"},
		})
	}))
	defer provider.Close()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("private-provider-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "oidc.json")
	b, err := json.Marshal(map[string]any{
		"callback_origin": "https://relay.example", "allow_loopback_http": true,
		"providers": []any{map[string]any{"id": "company", "name": "Company", "issuer": provider.URL,
			"client_id": "private-application-id", "client_secret_file": secret}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, b, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	output := make(commandReadyOutput, 1)
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- run(ctx, []string{"-listen", "127.0.0.1:0", "-pairing-mode", "oidc", "-oidc-config", config}, output)
	}()
	t.Cleanup(func() {
		cancel()
		for range done {
		}
	})
	var line string
	select {
	case line = <-output:
	case err := <-done:
		t.Fatalf("OIDC startup failed: %v", err)
	}
	if !strings.HasPrefix(line, "omo-relay listening on ") || strings.Contains(line, "private") {
		t.Fatalf("unexpected startup presentation: %q", line)
	}
	address := strings.TrimSpace(strings.TrimPrefix(line, "omo-relay listening on "))
	r, err := http.NewRequestWithContext(t.Context(), "GET", "http://"+address+"/v1/auth/providers", nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), `"mode":"oidc"`) || strings.Contains(string(body), "private") {
		t.Fatalf("configured discovery: %d %s %v", resp.StatusCode, body, err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestExecutableServeAndShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	address := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- serve(ctx, "127.0.0.1:0", "", func(addr string) { address <- addr })
	}()
	t.Cleanup(func() {
		cancel()
		for range done {
		}
	})
	addr := <-address
	// The running executable path serves the same routes with default admission off.
	r, err := http.NewRequestWithContext(t.Context(), "GET", "http://"+addr+"/notifications/office/"+strings.Repeat("a", 96), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Omo-Notification-Request", "YQ")
	r.Header.Set("Omo-Notification-MAC", strings.Repeat("A", 64))
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatal(resp.StatusCode)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Unknown flags or silent fallback must not hide an invalid pairing mode.
func TestPairingModeConfiguration(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-pairing-mode", "other"}, "pairing mode"},
		{[]string{"-pairing-mode", "oidc"}, "OIDC configuration"},
		{[]string{"-oidc-config", "missing"}, "OIDC configuration"},
	} {
		var out bytes.Buffer
		err := run(t.Context(), tc.args, &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%v: %v, want %q", tc.args, err, tc.want)
		}
	}
}

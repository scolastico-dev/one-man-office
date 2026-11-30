//go:build !windows

package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/apiclient"
	"github.com/scolastico-dev/one-man-office/internal/childenv/childenvtest"
)

// Windows does not support sending os.Interrupt through Process.Signal. This
// test exercises that Unix signal delivery; portable context cancellation is
// covered separately in relay_test.go.
func TestRelayOIDCConnectInterrupt(t *testing.T) {
	if os.Getenv("RELAY_INTERRUPT_HELPER") == "1" {
		isolate(t)
		newRelayClient = func() (*apiclient.Client, error) {
			return apiclient.NewWithTransport(apiclient.HandlerTransport(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/relay/connect":
					io.WriteString(w, `{"state":"sign_in_pending","mode":"oidc","login_id":"local-login","sign_in_url":"https://relay.example/v1/auth/browser/state"}`)
				case "/api/relay/login":
					var req map[string]any
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
						return
					}
					if req["cancel"] == true {
						fmt.Fprintln(os.Stdout, "HANDOFF_CANCELLED")
						io.WriteString(w, `{"state":"sign_in_cancelled","mode":"oidc"}`)
						return
					}
					// The parent sends SIGINT only after this exact request starts. No
					// injected ExecuteContext or timing assumption supplies cancellation.
					fmt.Fprintln(os.Stdout, "POLL_STARTED")
					<-r.Context().Done()
				default:
					t.Error("unexpected route", r.URL.Path)
				}
			})), ""), nil
		}
		command := Root("test")
		command.SetArgs([]string{"relay", "connect", "https://relay.example"})
		command.SetOut(io.Discard)
		command.SetErr(io.Discard)
		if err := command.Execute(); err == nil || !strings.Contains(err.Error(), "relay sign-in cancelled") {
			t.Errorf("interrupt did not report cancellation: %v", err)
		}
		return
	}
	home := isolate(t)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), binary, "-test.run=^TestRelayOIDCConnectInterrupt$")
	command.Env = append(childenvtest.ShellEnv(childenvtest.WithoutOmo(os.Environ()), home), "RELAY_INTERRUPT_HELPER=1")
	childenvtest.CheckOmo(t, command.Env, nil)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	scanner := bufio.NewScanner(stdout)
	var output strings.Builder
	interrupted := false
	for scanner.Scan() {
		line := scanner.Text()
		fmt.Fprintln(&output, line)
		if line == "POLL_STARTED" {
			if err := command.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			interrupted = true
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	err = command.Wait()
	waited = true
	if err != nil || !interrupted || !strings.Contains(output.String(), "HANDOFF_CANCELLED") {
		t.Fatalf("real interrupt did not clean up pending login: err=%v interrupted=%t\n%s\n%s", err, interrupted, output.String(), stderr.String())
	}
}

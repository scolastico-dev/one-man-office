package relayserver

import (
	"bytes"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/scolastico-dev/one-man-office/internal/relayproto"
)

// TestDeploymentProbe also runs against the actual executable/image from
// docker/relay/container_test.sh. Normal Go tests use an isolated in-process relay.
func TestDeploymentProbe(t *testing.T) {
	addr := os.Getenv("RELAY_TEST_URL")
	secretFile := os.Getenv("RELAY_TEST_PASSWORD_FILE")
	if addr == "" {
		_, addr = testRelay(t, Config{})
		secretFile = ""
	}
	var admission http.Header
	if secretFile != "" {
		secret, err := os.ReadFile(secretFile)
		if err != nil {
			t.Fatal("cannot read deployment probe secret")
		}
		r, _ := http.NewRequest("GET", addr, nil)
		r.SetBasicAuth("relay", strings.TrimSuffix(string(secret), "\n"))
		admission = r.Header
	}
	for _, path := range []string{"/v1/ws", "/notifications/office/" + strings.Repeat("a", 96)} {
		for _, wrong := range []bool{false, true} {
			r, _ := http.NewRequestWithContext(testContext(t), "GET", addr+path, nil)
			if wrong {
				r.SetBasicAuth("relay", "definitely-wrong")
			}
			resp, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if (resp.StatusCode == 401) != (secretFile != "") {
				t.Fatalf("deployment admission %s: %d", path, resp.StatusCode)
			}
			if len(body) != 0 && resp.StatusCode == 401 {
				t.Fatal("admission echoed content")
			}
		}
	}
	h := dial(t, addr, admission)
	send(t, h, relayproto.Control{Type: "host.register", HostID: "office"})
	receive(t, h, "host.registered")
	u := dial(t, addr, admission)
	send(t, u, relayproto.Control{Type: "ui.attach", HostID: "office"})
	attached := receive(t, u, "ui.attached")
	opened := receive(t, h, "ui.open")
	if !bytes.Equal(opened.Connection, attached.Connection) {
		t.Fatal("deployment routing handle mismatch")
	}
	send(t, u, relayproto.Control{Type: "forward", Connection: attached.Connection, Payload: []byte("deployment opaque payload")})
	m := receive(t, h, "forward")
	send(t, h, m)
	if m = receive(t, u, "forward"); string(m.Payload) != "deployment opaque payload" {
		t.Fatal("deployment payload changed")
	}
	r := pollRequest(testContext(t), addr)
	if admission != nil {
		r.Header.Set("Authorization", admission.Get("Authorization"))
	}
	result := startPoll(t, r)
	get := receive(t, h, "notification.get")
	send(t, h, relayproto.Control{Type: "notification.reply", QID: get.QID, Body: []byte("opaque encrypted notification envelope")})
	checkPoll(t, result, 200, []byte("opaque encrypted notification envelope"))
	h.CloseNow()
	if _, _, err := u.Read(testContext(t)); err == nil {
		t.Fatal("deployment host loss retained UI")
	}
	r = pollRequest(testContext(t), addr)
	if admission != nil {
		r.Header.Set("Authorization", admission.Get("Authorization"))
	}
	checkPoll(t, startPoll(t, r), 204, nil)
}

// systemRootsProblem says why pool cannot be the CA trust store of a relay
// that verifies public HTTPS providers ("" when it can).
func systemRootsProblem(pool *x509.CertPool, err error) string {
	if err != nil {
		return "system roots do not load: " + err.Error()
	}
	if pool == nil || len(pool.Subjects()) < 20 { //nolint:staticcheck // counts a Linux file-backed pool, which is what is asked
		return "the system trust store holds too few CA roots"
	}
	return ""
}

// TestSystemRootsProblem keeps the trust check itself honest: an empty pool
// and a failed load are reported, so the image probe cannot pass by accident.
func TestSystemRootsProblem(t *testing.T) {
	if systemRootsProblem(x509.NewCertPool(), nil) == "" {
		t.Error("an empty pool was accepted")
	}
	if systemRootsProblem(nil, errors.New("no roots")) == "" {
		t.Error("a failed load was accepted")
	}
}

// TestDeploymentTrustStore runs inside the actual relay image
// (docker/relay/container_test.sh, RELAY_TEST_IMAGE_TRUST=1): Go's default
// trust store there, the one verified OIDC HTTPS uses, must hold CA roots.
// It is not run elsewhere: a developer machine's CA roots are not the
// product's.
func TestDeploymentTrustStore(t *testing.T) {
	if os.Getenv("RELAY_TEST_IMAGE_TRUST") != "1" {
		t.Skip("checks the trust store of the relay image only; set by docker/relay/container_test.sh")
	}
	pool, err := x509.SystemCertPool()
	if problem := systemRootsProblem(pool, err); problem != "" {
		t.Fatal(problem)
	}
}

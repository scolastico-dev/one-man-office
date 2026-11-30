package archtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func relayDockerfile(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docker", "relay", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

// TestRelayImageCopiesEveryPackageTheRelayLinks derives the relay's own
// source packages from what ./cmd/omo-relay links, so the builder stage of
// the relay image, which copies selected folders, cannot lack one (it once
// lacked internal/textsafe and could not compile). The notices tool the build
// runs is copied too.
func TestRelayImageCopiesEveryPackageTheRelayLinks(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{if .Module}}{{if .Module.Main}}{{.ImportPath}}{{end}}{{end}}{{end}}", "./cmd/omo-relay")
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var copied []string
	for _, m := range regexp.MustCompile(`(?m)^COPY\s+(?:--\S+\s+)*(\S+)\s+\./\S*$`).FindAllStringSubmatch(relayDockerfile(t), -1) {
		copied = append(copied, strings.TrimSuffix(m[1], "/"))
	}
	want := []string{"tools/notices"}
	for _, pkg := range strings.Fields(string(raw)) {
		want = append(want, strings.TrimPrefix(pkg, module))
	}
	for _, dir := range want {
		covered := false
		for _, c := range copied {
			if dir == c || strings.HasPrefix(dir, c+"/") {
				covered = true
			}
		}
		if !covered {
			t.Errorf("docker/relay/Dockerfile does not COPY %s, which the relay build needs", dir)
		}
	}
	if !slices.Contains(want, "internal/textsafe") {
		t.Error("expected the relay to link internal/textsafe; update this guard if that changed on purpose")
	}
}

// TestRelayImageShipsTheCATrustStore keeps the scratch runtime able to verify
// public HTTPS providers: Go reads /etc/ssl/certs/ca-certificates.crt on
// Linux and a scratch image has no such file of its own.
func TestRelayImageShipsTheCATrustStore(t *testing.T) {
	text := relayDockerfile(t)
	if !regexp.MustCompile(`(?m)^RUN apk add .*\bca-certificates\b`).MatchString(text) {
		t.Error("the builder stage does not install ca-certificates")
	}
	if !regexp.MustCompile(`(?m)^COPY --from=builder /etc/ssl/certs/ca-certificates\.crt /etc/ssl/certs/ca-certificates\.crt$`).MatchString(text) {
		t.Error("the runtime stage does not copy the CA bundle to /etc/ssl/certs/ca-certificates.crt")
	}
	scratch := text[strings.LastIndex(text, "FROM scratch"):]
	if strings.Contains(scratch, "SSL_CERT") || strings.Contains(scratch, "InsecureSkipVerify") {
		t.Error("the runtime stage must keep normal certificate verification and the default trust store")
	}
}

package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEnvSessionOverContainerAndRelayOverBoth(t *testing.T) {
	e := NewEnv([]string{"PATH=/bin", "HTTPS_PROXY=http://old", "BROKEN"}, map[string]string{"HTTPS_PROXY": "http://proxy-env.ws-1:8080", "A": "1"})
	if e["PATH"] != "/bin" || e["A"] != "1" || e["HTTPS_PROXY"] != "http://proxy-env.ws-1:8080" {
		t.Fatalf("env = %v", e)
	}
	e.UseRelay("http://127.0.0.1:3128", "agentd.example")
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
		if e[k] != "http://127.0.0.1:3128" {
			t.Errorf("%s = %q, want the relay", k, e[k])
		}
	}
	if e["NO_PROXY"] != "agentd.example" || e["no_proxy"] != "agentd.example" {
		t.Errorf("NO_PROXY = %q, no_proxy = %q", e["NO_PROXY"], e["no_proxy"])
	}
	e.Default("PATH", "/other")
	e.Default("KUBERNETES_SERVICE_HOST", "169.254.169.254")
	if e["PATH"] != "/bin" || e["KUBERNETES_SERVICE_HOST"] != "169.254.169.254" {
		t.Errorf("Default: %v", e)
	}
	if l := e.List(); !slices.IsSorted(l) || !slices.Contains(l, "A=1") {
		t.Errorf("List() = %v", l)
	}
}

func TestTrustProxyCA(t *testing.T) {
	dir := t.TempDir()
	system, ca, empty := filepath.Join(dir, "system.crt"), filepath.Join(dir, "ca.crt"), filepath.Join(dir, "empty.crt")
	for f, v := range map[string]string{system: "SYSTEM", ca: "PROXY", empty: ""} {
		if err := os.WriteFile(f, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e := Env{}
	if err := e.TrustProxyCA(system, empty, dir); err != nil || len(e) != 0 {
		t.Fatalf("an empty CA changed the env: %v %v", e, err)
	}
	if err := e.TrustProxyCA(system, ca, dir); err != nil {
		t.Fatal(err)
	}
	bundle, err := os.ReadFile(e["SSL_CERT_FILE"])
	if err != nil || !strings.Contains(string(bundle), "SYSTEM") || !strings.Contains(string(bundle), "PROXY") {
		t.Fatalf("bundle = %q, %v", bundle, err)
	}
	if e["CURL_CA_BUNDLE"] != e["SSL_CERT_FILE"] || e["REQUESTS_CA_BUNDLE"] != e["SSL_CERT_FILE"] || e["NODE_EXTRA_CA_CERTS"] != ca {
		t.Fatalf("env = %v", e)
	}
}

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeRefusesAnUpstreamThatIsNotHTTP(t *testing.T) {
	for _, upstream := range []string{"", "https://proxy:8080", "socks5://proxy:1080", "http://"} {
		if err := serve(t.Context(), []string{"-listen", "127.0.0.1:0", "-upstream", upstream}, discard()); err == nil {
			t.Errorf("serve -upstream %q: no error", upstream)
		}
	}
}

// A stopped relay returns no error, and an upstream with no port is the proxy on port 80.
func TestServeStopsWithItsContext(t *testing.T) {
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := serve(ctx, []string{"-listen", "127.0.0.1:0", "-upstream", "http://proxy-env-a.ws-b"}, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("serve after its context ended: %v", err)
	}
	if !strings.Contains(logs.String(), `"upstream":"proxy-env-a.ws-b:80"`) {
		t.Errorf("serve logged %s; want upstream proxy-env-a.ws-b:80", logs.String())
	}
}

func TestNewTokensRefuses(t *testing.T) {
	dir, ca := workItem(t), filepath.Join(t.TempDir(), "ca.crt")
	_ = os.WriteFile(ca, []byte("not a certificate"), 0o600)
	cases := map[string][]string{
		"token URL not https": {"http://ctl:8443/v1/session-tokens", ca},
		"CA missing":          {"https://ctl:8443/v1/session-tokens", filepath.Join(dir, "missing.crt")},
		"CA holds no PEM":     {"https://ctl:8443/v1/session-tokens", ca},
	}
	for name, c := range cases {
		if _, err := newTokens(c[0], c[1], dir, discard()); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The token client trusts only the given root, speaks TLS 1.3 and sends the work item's Basic.
func TestNewTokensFetchesOverTLS(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "sesn_1" || pass != "work/+=" || r.TLS == nil || r.TLS.Version != tls.VersionTLS13 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"tok-1","token_type":"Bearer","expires_in":3600}`))
	}))
	srv.StartTLS()
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.crt")
	_ = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	tokens, err := newTokens(srv.URL+"/v1/session-tokens", ca, workItem(t), discard())
	if err != nil {
		t.Fatal(err)
	}
	if token, err := tokens.Get(t.Context()); err != nil || token != "tok-1" {
		t.Errorf("Get: %q, %v; want tok-1", token, err)
	}
}

func TestWaitRefusesANonPositiveTimeout(t *testing.T) {
	if err := wait(t.Context(), []string{"-timeout", "0s"}, discard()); err == nil {
		t.Error("wait -timeout 0s: no error")
	}
}

func workItem(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	secret := base64.RawURLEncoding.EncodeToString([]byte(`{"sessions_token":"work/+="}`))
	_ = os.WriteFile(filepath.Join(dir, "secret"), []byte(secret), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "session_id"), []byte("sesn_1"), 0o600)
	return dir
}

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

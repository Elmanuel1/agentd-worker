package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// tlsServer starts an HTTPS server and returns it with a file holding its certificate as PEM.
func tlsServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.crt")
	_ = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	return srv, ca
}

// T3: a token endpoint whose certificate the given root did not sign gets no work token.
func TestNewTokensRefusesAnotherRoot(t *testing.T) {
	var reached atomic.Bool
	srv, _ := tlsServer(t, func(http.ResponseWriter, *http.Request) { reached.Store(true) })
	tokens, err := newTokens(srv.URL, otherRoot(t), workItem(t), discard())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.Get(t.Context()); err == nil || reached.Load() {
		t.Errorf("Get against another root's certificate: err %v, reached %v; want a TLS failure", err, reached.Load())
	}
}

// otherRoot writes a fresh self-signed root as PEM; httptest gives every TLS server one certificate.
func otherRoot(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "other root"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "other.crt")
	_ = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	return ca
}

func TestNewTokensRefusesARedirect(t *testing.T) {
	var followed atomic.Bool
	target, _ := tlsServer(t, func(http.ResponseWriter, *http.Request) { followed.Store(true) })
	srv, ca := tlsServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) })
	tokens, err := newTokens(srv.URL, ca, workItem(t), discard())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.Get(t.Context()); err == nil || followed.Load() {
		t.Errorf("Get on a redirect: err %v, followed %v; want an error and no second request", err, followed.Load())
	}
}

func TestNewTokensNeedsTheWorkItem(t *testing.T) {
	_, ca := tlsServer(t, func(http.ResponseWriter, *http.Request) {})
	dir := workItem(t)
	_ = os.Remove(filepath.Join(dir, "session_id"))
	if _, err := newTokens("https://ctl:8443/v1/session-tokens", ca, dir, discard()); err == nil {
		t.Error("newTokens without session_id: no error")
	}
}

func TestServeWithATokenURL(t *testing.T) {
	_, ca := tlsServer(t, func(http.ResponseWriter, *http.Request) {})
	args := []string{"-listen", "127.0.0.1:0", "-upstream", "http://proxy:8080", "-work-item", workItem(t), "-token-url", "https://ctl:8443/v1/session-tokens"}
	if err := serve(t.Context(), append(args, "-ca", filepath.Join(t.TempDir(), "missing.crt")), discard()); err == nil {
		t.Error("serve with a missing -ca: no error")
	}
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := serve(ctx, append(args, "-ca", ca), slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("serve: %v", err)
	}
	if !strings.Contains(logs.String(), `"session_tokens":true`) {
		t.Errorf("serve logged %s; want session_tokens true", logs.String())
	}
}

func TestServeRefusesATakenAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := serve(t.Context(), []string{"-listen", ln.Addr().String(), "-upstream", "http://proxy:8080"}, discard()); err == nil {
		t.Error("serve on a taken address: no error")
	}
}

func TestWaitCommand(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer proxy.Close()
	if err := wait(t.Context(), []string{"-relay", proxy.Listener.Addr().String(), "-timeout", "5s"}, discard()); err != nil {
		t.Errorf("wait on an answering proxy: %v", err)
	}
	proxy.Close()
	if err := wait(t.Context(), []string{"-relay", proxy.Listener.Addr().String(), "-timeout", "50ms"}, discard()); err == nil {
		t.Error("wait on a closed port: no error")
	}
}

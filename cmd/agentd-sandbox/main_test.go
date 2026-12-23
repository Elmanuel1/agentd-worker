package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// TestHelperWorker stands in for Anthropic's script: it records its environment and writes an
// output.
func TestHelperWorker(t *testing.T) {
	out := os.Getenv("HELPER_OUT")
	if out == "" {
		t.Skip("run only as the sandbox's worker")
	}
	_ = os.WriteFile(filepath.Join(out, "env"), []byte(strings.Join(os.Environ(), "\n")), 0o600)
	_ = os.WriteFile(filepath.Join(out, "outputs", "result.json"), []byte(`{"ok":true}`), 0o600)
	os.Exit(0)
}

// agentd serves one file resource and takes uploads.
type agentd struct {
	mu      sync.Mutex
	uploads []string
}

func (a *agentd) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case r.URL.Path == "/v1/sessions/sesn_1":
		fmt.Fprint(w, `{"resources":[{"type":"file","file_id":"file_in","mount_path":"/blocks.json"}]}`)
	case r.URL.Path == "/v1/files/file_in/content":
		fmt.Fprint(w, "blocks")
	case r.Method == http.MethodGet && r.URL.Path == "/v1/files":
		fmt.Fprint(w, `{"data":[{"id":"file_in","filename":"sheet.json","path":"u0/sheet.json","scope":{"type":"session","id":"sesn_1"}}],"has_more":false}`)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/files":
		_, h, _ := r.FormFile("file")
		a.uploads = append(a.uploads, h.Filename)
		fmt.Fprint(w, `{"id":"file_out"}`)
	}
}

// pairProxy answers every CONNECT with 200 and closes the tunnel.
func pairProxy(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 4096)
				_, _ = c.Read(buf)
				_, _ = io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			}()
		}
	}()
	return "http://" + ln.Addr().String()
}

func setup(t *testing.T, proxy string, extra ...string) (dir string, api *agentd, agentdHost string) {
	dir = t.TempDir()
	api = &agentd{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	work := filepath.Join(dir, "run", "work-item")
	for _, d := range []string{work, filepath.Join(dir, "outputs"), filepath.Join(dir, "uploads")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := `"GITHUB_TOKEN":"agentd-ph-1"`
	if proxy != "" {
		env += `,"HTTPS_PROXY":"` + proxy + `"`
	}
	for _, e := range extra {
		env += "," + e
	}
	secret := base64.RawURLEncoding.EncodeToString([]byte(`{"sessions_token":"tok","environment_variables":{` + env + `}}`))
	for name, v := range map[string]string{"session_id": "sesn_1", "base_url": srv.URL, "secret": secret} {
		if err := os.WriteFile(filepath.Join(work, name), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{
		"CMA_SHARED_DIR": filepath.Join(dir, "run"), "AGENTD_CLOUD": "1", "AGENTD_ANTHROPIC_WORKER": os.Args[0],
		"AGENTD_UPLOADS_DIR": filepath.Join(dir, "uploads"), "AGENTD_OUTPUTS_DIR": filepath.Join(dir, "outputs"),
		"AGENTD_PROXY_CA": filepath.Join(dir, "none.crt"), "AGENTD_PROXY_WAIT_SECONDS": "2", "HELPER_OUT": dir, "AGENTD_KEPT_DIR": filepath.Join(dir, "kept"), "AGENTD_SESSION_DIR": filepath.Join(dir, "session"),
		"KUBERNETES_SERVICE_HOST": "",
	} {
		t.Setenv(k, v)
	}
	_ = os.Unsetenv("KUBERNETES_SERVICE_HOST")
	return dir, api, strings.Split(strings.TrimPrefix(srv.URL, "http://"), ":")[0]
}

func TestRunsACloudSessionThroughTheRelay(t *testing.T) {
	dir, api, host := setup(t, pairProxy(t))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	code, err := run(ctx, slog.New(slog.DiscardHandler), []string{"-test.run=TestHelperWorker"})
	if err != nil || code != 0 {
		t.Fatalf("run = %d, %v", code, err)
	}
	env, _ := os.ReadFile(filepath.Join(dir, "env"))
	for _, want := range []string{"GITHUB_TOKEN=agentd-ph-1", "NO_PROXY=" + host, "KUBERNETES_SERVICE_HOST=169.254.169.254"} {
		if !strings.Contains("\n"+string(env)+"\n", "\n"+want+"\n") {
			t.Errorf("the worker's environment has no %s", want)
		}
	}
	// The relay listens on a loopback port the system picked, and both proxy variables name it.
	proxies := regexp.MustCompile(`(?m)^(?:HTTPS_PROXY|https_proxy)=(.*)$`).FindAllStringSubmatch(string(env), -1)
	if len(proxies) != 2 || proxies[0][1] != proxies[1][1] || !strings.HasPrefix(proxies[0][1], "http://127.0.0.1:") || strings.HasSuffix(proxies[0][1], ":0") {
		t.Errorf("the worker's proxy variables = %v, want one loopback relay address", proxies)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "uploads", "blocks.json")); err != nil || string(got) != "blocks" {
		t.Errorf("staged blocks.json = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "outputs", "u0", "sheet.json")); err != nil || string(got) != "blocks" {
		t.Errorf("restored sheet.json = %q, %v", got, err)
	}
	if len(api.uploads) != 1 || api.uploads[0] != "result.json" {
		t.Errorf("outputs saved = %v, want result.json", api.uploads)
	}
}

func TestTakesTheSessionTokenURLFromTheWorkSecret(t *testing.T) {
	setup(t, pairProxy(t), `"AGENTD_SESSION_TOKEN_URL":"http://ctl:8443/v1/session-tokens"`)
	t.Setenv("AGENTD_SESSION_TOKEN_URL", "")
	_, err := run(context.Background(), slog.New(slog.DiscardHandler), []string{"-test.run=TestHelperWorker"})
	if err == nil || !strings.Contains(err.Error(), "is not an https URL") {
		t.Fatalf("run = %v, want the work secret's token URL refused as not https", err)
	}
}

func TestFailsClosedWhenNoCONNECTGetsThrough(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := "http://" + ln.Addr().String()
	_ = ln.Close()
	dir, _, _ := setup(t, dead)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := run(ctx, slog.New(slog.DiscardHandler), []string{"-test.run=TestHelperWorker"}); err == nil {
		t.Fatal("the worker ran though no CONNECT reached the pair proxy")
	}
	if _, err := os.Stat(filepath.Join(dir, "env")); err == nil {
		t.Fatal("the worker started")
	}
}

// agentd-sandbox runs at cma-sandbox-worker's path in agentd's sandbox image (IM-2), because the
// chart fixes the worker container's command. It waits for the work item, exports the work secret's
// environment_variables (ant does not), points a cloud session's tools at the relay to its pair
// proxy (W6), stages a cloud session's files (IM-5) and restores what its last sandbox left under
// /mnt/session, then runs Anthropic's script, which runs ant: in the cloud image as a child, saving
// the session's outputs and keeping /mnt/session on its volume; in a self-hosted image in its place.
package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/Elmanuel1/agentd-worker/internal/relay"
	"github.com/Elmanuel1/agentd-worker/internal/sandbox"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil)).With("component", "agentd-sandbox")
	code, err := run(context.Background(), log, os.Args[1:])
	if err != nil {
		log.Error("refusing to run the session", "error", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func seconds(k string, def int) time.Duration {
	n, err := strconv.Atoi(os.Getenv(k))
	if err != nil || n <= 0 {
		n = def
	}
	return time.Duration(n) * time.Second
}

func run(ctx context.Context, log *slog.Logger, args []string) (int, error) {
	item, err := sandbox.WaitWorkItem(ctx, getenv("CMA_SHARED_DIR", "/run/cma")+"/work-item", time.Second)
	if err != nil {
		return 0, err
	}
	cloud := os.Getenv("AGENTD_CLOUD") != ""
	env := sandbox.NewEnv(os.Environ(), item.Env)
	worker := getenv("AGENTD_ANTHROPIC_WORKER", "/usr/local/bin/cma-sandbox-worker-anthropic")
	// A cloud session's secret names its pair proxy in HTTPS_PROXY (agentd D63). Tools reach it
	// through the relay, which adds the session token tools cannot send. The worker starts only once
	// a CONNECT through the relay gets the proxy's answer; past the wait it fails closed (EPC-24). A
	// self-hosted image leaves the session's own proxy settings alone.
	if upstream := item.Env["HTTPS_PROXY"]; cloud && upstream != "" {
		relayAddr, err := startRelay(ctx, log, item, upstream)
		if err != nil {
			return 0, err
		}
		env.UseRelay("http://"+relayAddr, item.Host())
		proxyCA := getenv("AGENTD_PROXY_CA", "/usr/local/share/agentd/proxy-ca.crt")
		if err := env.TrustProxyCA(getenv("AGENTD_SYSTEM_CA", "/etc/ssl/certs/ca-certificates.crt"), proxyCA, os.TempDir()); err != nil {
			return 0, err
		}
		wait, cancel := context.WithTimeout(ctx, seconds("AGENTD_PROXY_WAIT_SECONDS", 120))
		defer cancel()
		if err := relay.Wait(wait, relayAddr, getenv("AGENTD_PROXY_PROBE", "api.anthropic.com:443"), time.Second); err != nil {
			return 0, err
		}
	}
	// Off Kubernetes there is no API server for Anthropic's isolation check to probe, so it probes the
	// metadata address again in its place.
	env.Default("KUBERNETES_SERVICE_HOST", "169.254.169.254")
	env.Default("KUBERNETES_SERVICE_PORT", "80")
	if !cloud {
		return 0, syscall.Exec(worker, append([]string{worker}, args...), env.List())
	}
	// agentd is reached directly, never through the session's proxy.
	api := sandbox.API{Item: item, Client: &http.Client{Timeout: 5 * time.Minute, Transport: &http.Transport{Proxy: nil}}}
	staged, err := api.StageFiles(ctx, getenv("AGENTD_UPLOADS_DIR", "/mnt/session/uploads"))
	if err != nil {
		return 0, err
	}
	// The session's files are kept on its /workspace volume, the one thing the next sandbox of the
	// session gets back. They are restored after staging, which writes mounted files read-only, and
	// the staged files are not kept: staging writes them again.
	keptDir := getenv("AGENTD_KEPT_DIR", "/workspace/.agentd")
	kept := &sandbox.Kept{Dir: getenv("AGENTD_SESSION_DIR", "/mnt/session"), Store: filepath.Join(keptDir, "session"), Staged: staged, Log: log}
	kept.Restore()
	outputs := &sandbox.Outputs{Dir: getenv("AGENTD_OUTPUTS_DIR", "/mnt/session/outputs"), State: filepath.Join(keptDir, "outputs.json"), API: api, Log: log}
	// A session whose volume was deleted gets its saved outputs back from agentd.
	if err := outputs.Restore(ctx); err != nil {
		return 0, err
	}
	// The copy is made before outputs are saved, so slow uploads cannot use up a stopping sandbox's
	// grace before it. An output the copy holds older than its record is saved again after a
	// restart, never skipped.
	return sandbox.RunWorker(ctx, worker, args, env.List(), seconds("AGENTD_OUTPUT_SYNC_SECONDS", 15), kept, outputs)
}

// startRelay serves the relay in this process for the session's life, on a loopback port the system
// picks, and returns its address: only this process tells the tools where it is.
func startRelay(ctx context.Context, log *slog.Logger, item sandbox.WorkItem, upstream string) (string, error) {
	proxy, err := relay.ProxyAddr(upstream)
	if err != nil {
		return "", err
	}
	// The controller's session-token URL comes with the pair proxy, in the work secret's environment
	// variables: it names one deployment, so the image does not carry it.
	var tokens *relay.Tokens
	if tokenURL := item.Env["AGENTD_SESSION_TOKEN_URL"]; tokenURL != "" {
		tokens, err = relay.NewTokens(tokenURL, getenv("AGENTD_PROXY_CA", "/usr/local/share/agentd/proxy-ca.crt"), item.Session, item.Token, log)
		if err != nil {
			return "", err
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	relayAddr := ln.Addr().String()
	srv := &http.Server{Handler: relay.New(proxy, tokens, log), ReadHeaderTimeout: 30 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	context.AfterFunc(ctx, func() { _ = srv.Close() })
	log.Info("relay listening", "listen", relayAddr, "upstream", proxy, "session_tokens", tokens != nil)
	return relayAddr, nil
}

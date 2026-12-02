// agentd-relay is a sandbox's local proxy (W6). The wrapper starts it and points tools at it.
//
//	agentd-relay serve -upstream <pair proxy URL> -work-item <dir> [-token-url <https URL> -ca <PEM file>]
//	agentd-relay wait -target <host:port> -timeout 120s
package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Elmanuel1/agentd-worker/internal/ids"
	"github.com/Elmanuel1/agentd-worker/internal/relay"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil)).With("component", "agentd-relay")
	if len(os.Args) < 2 {
		log.Error("usage: agentd-relay serve|wait [flags]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	commands := map[string]func(context.Context, []string, *slog.Logger) error{"serve": serve, "wait": wait}
	run, ok := commands[os.Args[1]]
	if !ok {
		log.Error("unknown command, want serve or wait", "command", os.Args[1])
		os.Exit(2)
	}
	if err := run(ctx, os.Args[2:], log); err != nil {
		log.Error("agentd-relay stopped", "command", os.Args[1], "error", err)
		stop()
		os.Exit(1)
	}
}

func serve(ctx context.Context, args []string, log *slog.Logger) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:3128", "address tools reach the relay on")
	upstream := fs.String("upstream", "", "the pair proxy, the work secret's HTTPS_PROXY")
	workItem := fs.String("work-item", "/run/cma/work-item", "the work item directory")
	tokenURL := fs.String("token-url", "", "the controller's session token URL; empty sends no Bearer header")
	caFile := fs.String("ca", "", "PEM root that signs the controller's certificate")
	if err := fs.Parse(args); err != nil {
		return err
	}
	u, err := url.Parse(*upstream)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" {
		return fmt.Errorf("-upstream %q is not an http:// proxy URL", *upstream)
	}
	proxy := net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "80"))
	var tokens *relay.Tokens
	if *tokenURL != "" {
		tokens, err = newTokens(*tokenURL, *caFile, *workItem, log)
	}
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	log.Info("relay listening", "listen", ln.Addr().String(), "upstream", proxy, "session_tokens", tokens != nil)
	srv := &http.Server{Handler: relay.New(proxy, tokens, log), ReadHeaderTimeout: 30 * time.Second}
	stopped := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stopped()
	err = srv.Serve(ln)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func newTokens(tokenURL, caFile, workItem string, log *slog.Logger) (*relay.Tokens, error) {
	u, err := url.Parse(tokenURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("-token-url %q is not an https URL", tokenURL)
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("reading -ca: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("-ca %s holds no PEM certificate", caFile)
	}
	session, workToken, err := readWorkItem(workItem)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy:           nil,
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &relay.Tokens{URL: tokenURL, Session: session, WorkToken: workToken, Client: client, Now: time.Now, Log: log}, nil
}

// readWorkItem reads the session id and work token from the work item the fetch container leaves.
func readWorkItem(dir string) (ids.SessionID, ids.WorkToken, error) {
	id, err := os.ReadFile(filepath.Join(dir, "session_id"))
	if err != nil {
		return "", ids.WorkToken{}, err
	}
	session, err := ids.ParseSessionID(strings.TrimSpace(string(id)))
	if err != nil {
		return "", ids.WorkToken{}, err
	}
	secret, err := os.ReadFile(filepath.Join(dir, "secret"))
	if err != nil {
		return "", ids.WorkToken{}, err
	}
	workToken, err := ids.NewSecret(strings.TrimSpace(string(secret))).WorkToken()
	return session, workToken, err
}

func wait(ctx context.Context, args []string, _ *slog.Logger) error {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	addr := fs.String("relay", "127.0.0.1:3128", "the relay's address")
	target := fs.String("target", "api.anthropic.com:443", "host:port to CONNECT to")
	timeout := fs.Duration("timeout", 120*time.Second, "how long to wait")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *timeout <= 0 {
		return errors.New("-timeout must be positive")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	return relay.Wait(ctx, *addr, *target, time.Second)
}

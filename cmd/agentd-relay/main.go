// agentd-relay is a sandbox's local proxy (W6). The wrapper starts it and points tools at it.
//
//	agentd-relay serve -upstream <pair proxy URL> -work-item <dir> [-token-url <https URL> -ca <PEM file>]
//	agentd-relay wait -target <host:port> -timeout 120s
package main

import (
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
	"time"

	"github.com/Elmanuel1/agentd-worker/internal/relay"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil)).With("component", "agentd-relay")
	if len(os.Args) < 2 {
		log.Error("usage: agentd-relay serve|wait [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:], log)
	case "wait":
		err = wait(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q, want serve or wait", os.Args[1])
	}
	if err != nil {
		log.Error("agentd-relay stopped", "command", os.Args[1], "error", err)
		os.Exit(1)
	}
}

func serve(args []string, log *slog.Logger) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:3128", "address tools reach the relay on")
	upstream := fs.String("upstream", "", "the pair proxy, the work secret's HTTPS_PROXY")
	workItem := fs.String("work-item", "/run/cma/work-item", "the work item directory")
	tokenURL := fs.String("token-url", "", "the controller's session token URL; empty sends no Bearer header")
	caFile := fs.String("ca", "", "PEM root that signs the controller's certificate")
	if err := fs.Parse(args); err != nil {
		return err
	}
	proxy, err := upstreamAddr(*upstream)
	if err != nil {
		return err
	}
	var tokens *relay.Tokens
	if *tokenURL != "" {
		if tokens, err = newTokens(*tokenURL, *caFile, *workItem); err != nil {
			return err
		}
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	log.Info("relay listening", "listen", ln.Addr().String(), "upstream", proxy, "session_tokens", tokens != nil)
	srv := &http.Server{Handler: relay.New(proxy, tokens, log), ReadHeaderTimeout: 30 * time.Second}
	return srv.Serve(ln)
}

// upstreamAddr returns host:port of an http proxy URL, dropping any userinfo.
func upstreamAddr(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" {
		return "", fmt.Errorf("-upstream %q is not an http:// proxy URL", raw)
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return net.JoinHostPort(u.Hostname(), port), nil
}

func newTokens(tokenURL, caFile, workItem string) (*relay.Tokens, error) {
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
	session, workToken, err := relay.ReadWorkItem(workItem)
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
	return &relay.Tokens{URL: tokenURL, Session: session, WorkToken: workToken, Client: client, Now: time.Now}, nil
}

func wait(args []string) error {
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
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	return relay.Wait(ctx, *addr, *target, time.Second)
}

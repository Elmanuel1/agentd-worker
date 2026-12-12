package relay

import (
	"cmp"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/Elmanuel1/agentd-worker/internal/ids"
)

// NewTokens gets session tokens from the controller's https token URL, trusting only the PEM root
// in caFile, with Basic of the session id and work token.
func NewTokens(tokenURL, caFile string, session ids.SessionID, workToken ids.WorkToken, log *slog.Logger) (*Tokens, error) {
	u, err := url.Parse(tokenURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("token URL %q is not an https URL", tokenURL)
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("reading the CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no PEM certificate", caFile)
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy:           nil,
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Tokens{URL: tokenURL, Session: session, WorkToken: workToken, Client: client, Now: time.Now, Log: log}, nil
}

// ProxyAddr is the host:port of the pair proxy that upstream, an http:// proxy URL, names.
func ProxyAddr(upstream string) (string, error) {
	u, err := url.Parse(upstream)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" {
		return "", fmt.Errorf("upstream %q is not an http:// proxy URL", upstream)
	}
	return net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "80")), nil
}

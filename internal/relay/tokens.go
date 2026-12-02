// Package relay is a sandbox's local proxy (W6). Tools send only Basic from HTTPS_PROXY, so the
// relay trades the session's work token for a short-lived session token at the egress proxy
// controller and forwards each CONNECT and absolute-form request to the pair proxy with
// Proxy-Authorization: Bearer of that token.
package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Elmanuel1/agentd-worker/internal/ids"
)

// ErrNoSessionToken means the relay holds no valid session token, so it refuses with 407.
var ErrNoSessionToken = errors.New("no valid session token")

// retryAfter spaces renewals after one fails while the old token is still valid, so requests keep
// using it instead of each waiting on the token endpoint.
const retryAfter = 30 * time.Second

// Tokens gets the session token from the controller's token URL with Basic of the session id and
// work token, and renews it at half its life. Its methods are safe for concurrent use.
type Tokens struct {
	URL       string
	Session   ids.SessionID
	WorkToken ids.WorkToken
	Client    *http.Client
	Now       func() time.Time
	Log       *slog.Logger

	mu      sync.Mutex
	token   string
	renewAt time.Time
	expires time.Time
}

// Get returns the current token, renewing it once half its life has passed. A failed renewal
// keeps the old token until it expires and is retried after retryAfter.
func (t *Tokens) Get(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.Now()
	if t.token != "" && now.Before(t.renewAt) && now.Before(t.expires) {
		return t.token, nil
	}
	err := t.fetch(ctx, now)
	if err == nil {
		return t.token, nil
	}
	if t.token == "" || !t.Now().Before(t.expires) {
		t.token = ""
		return "", err
	}
	t.Log.Warn("renewing the session token failed; keeping the current one", "expires", t.expires, "error", err)
	t.renewAt = now.Add(retryAfter)
	return t.token, nil
}

// Renew replaces a token the proxy refused, unless another request has already replaced it.
// On failure the relay holds no token.
func (t *Tokens) Renew(ctx context.Context, refused string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.Now()
	if t.token != "" && t.token != refused && now.Before(t.expires) {
		return t.token, nil
	}
	if err := t.fetch(ctx, now); err != nil {
		t.token = ""
		return "", err
	}
	return t.token, nil
}

// tokenResponse is RFC 8693's token exchange response (section 2.2.1).
type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

func (t *Tokens) fetch(ctx context.Context, now time.Time) error {
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodPost, t.URL, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNoSessionToken, err)
	}
	req.SetBasicAuth(string(t.Session), t.WorkToken.Reveal())
	resp, err := t.Client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNoSessionToken, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: the token endpoint answered %s", ErrNoSessionToken, resp.Status)
	}
	var body tokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return fmt.Errorf("%w: reading the token response: %w", ErrNoSessionToken, err)
	}
	if body.AccessToken == "" || !strings.EqualFold(body.TokenType, "Bearer") || body.ExpiresIn <= 0 {
		return fmt.Errorf("%w: the token response has no Bearer token with a positive expires_in", ErrNoSessionToken)
	}
	life := time.Duration(body.ExpiresIn) * time.Second
	t.token, t.expires, t.renewAt = body.AccessToken, now.Add(life), now.Add(life/2)
	return nil
}

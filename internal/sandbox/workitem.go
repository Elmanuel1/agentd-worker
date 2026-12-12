// Package sandbox is agentd's part of the sandbox's worker container, run in place of
// cma-sandbox-worker (IM-2): it reads the work item, sets the session's environment, starts the
// relay to a cloud session's pair proxy, stages its files and saves its outputs, around
// Anthropic's script, which it runs unchanged.
package sandbox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Elmanuel1/agentd-worker/internal/ids"
)

// WorkItem is what the fetch container leaves in the work-item directory (A6).
type WorkItem struct {
	Dir     string
	Session ids.SessionID
	BaseURL string
	Token   ids.WorkToken
	// Env is the work secret's environment_variables that a session may set: a shell name that
	// does not start with ANTHROPIC_, which would replace the worker's own settings.
	Env map[string]string
}

var shellName = regexp.MustCompile(`\A[A-Za-z_][A-Za-z0-9_]*\z`)

// WaitWorkItem waits until the secret, the last file fetch writes, is readable, then reads the
// work item.
func WaitWorkItem(ctx context.Context, dir string, every time.Duration) (WorkItem, error) {
	secret := filepath.Join(dir, "secret")
	for {
		if f, err := os.Open(secret); err == nil {
			_ = f.Close()
			return ReadWorkItem(dir)
		}
		select {
		case <-ctx.Done():
			return WorkItem{}, ctx.Err()
		case <-time.After(every):
		}
	}
}

// ReadWorkItem reads a complete work item.
func ReadWorkItem(dir string) (WorkItem, error) {
	read := func(name string) (string, error) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(b)), err
	}
	secret, err := read("secret")
	if err != nil {
		return WorkItem{}, err
	}
	session, err := read("session_id")
	if err != nil {
		return WorkItem{}, err
	}
	base, err := read("base_url")
	if err != nil {
		return WorkItem{}, err
	}
	token, err := ids.NewSecret(secret).WorkToken()
	if err != nil {
		return WorkItem{}, err
	}
	env, err := secretEnv(secret)
	if err != nil {
		return WorkItem{}, err
	}
	return WorkItem{Dir: dir, Session: ids.SessionID(session), BaseURL: strings.TrimRight(base, "/"), Token: token, Env: env}, nil
}

// secretEnv decodes the secret's URL-safe base64 JSON, with or without padding, and keeps the
// environment_variables a session may set.
func secretEnv(secret string) (map[string]string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(secret, "="))
	if err != nil {
		return nil, fmt.Errorf("decoding work secret: %w", err)
	}
	var payload struct {
		Env map[string]string `json:"environment_variables"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, errors.New("work secret is not JSON")
	}
	env := map[string]string{}
	for k, v := range payload.Env {
		if shellName.MatchString(k) && !strings.HasPrefix(k, "ANTHROPIC_") {
			env[k] = v
		}
	}
	return env, nil
}

// Host is agentd's host name, which tools reach directly rather than through the proxy.
func (w WorkItem) Host() string {
	h := w.BaseURL
	if i := strings.Index(h, "://"); i >= 0 {
		h = h[i+3:]
	}
	if i := strings.IndexAny(h, "/:"); i >= 0 {
		h = h[:i]
	}
	return h
}

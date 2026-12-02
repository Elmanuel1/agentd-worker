package relay

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ReadWorkItem returns the session id and work token from the work item the fetch container
// leaves in dir: session_id, and secret, URL-safe base64 JSON with or without padding.
func ReadWorkItem(dir string) (session, workToken string, err error) {
	id, err := os.ReadFile(filepath.Join(dir, "session_id"))
	if err != nil {
		return "", "", err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "secret"))
	if err != nil {
		return "", "", err
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(strings.TrimSpace(string(raw)), "="))
	if err != nil {
		return "", "", fmt.Errorf("decoding the work secret: %w", err)
	}
	var secret struct {
		SessionsToken string `json:"sessions_token"`
	}
	if err := json.Unmarshal(payload, &secret); err != nil {
		return "", "", fmt.Errorf("reading the work secret: %w", err)
	}
	session = strings.TrimSpace(string(id))
	if session == "" || secret.SessionsToken == "" {
		return "", "", fmt.Errorf("the work item has no session id or no sessions_token")
	}
	return session, secret.SessionsToken, nil
}

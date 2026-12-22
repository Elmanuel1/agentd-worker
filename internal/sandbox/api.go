package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	// apiVersion is the anthropic-version agentd requires on every request: without it, a 400.
	apiVersion   = "2023-06-01"
	betaSessions = "managed-agents-2026-04-01"
	betaFiles    = "files-api-2025-04-14"
)

// API is agentd's public API as the session's work token reaches it (agentd D24): its session's
// mounted files, and its outputs.
type API struct {
	Item   WorkItem
	Client *http.Client
}

// statusError is agentd's answer to a call it did not serve.
type statusError struct {
	call, status string
	code         int
}

func (e *statusError) Error() string { return e.call + ": " + e.status }

func (a API) do(ctx context.Context, method, path, beta, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.Item.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.Item.Token.Reveal())
	req.Header.Set("anthropic-version", apiVersion)
	req.Header.Set("anthropic-beta", beta)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		_ = resp.Body.Close()
		return nil, &statusError{call: method + " " + path, status: resp.Status, code: resp.StatusCode}
	}
	return resp, nil
}

// Mount is one of the session's file resources.
type Mount struct {
	FileID    string `json:"file_id"`
	MountPath string `json:"mount_path"`
}

// Mounts lists the session's file resources.
func (a API) Mounts(ctx context.Context) ([]Mount, error) {
	resp, err := a.do(ctx, http.MethodGet, "/v1/sessions/"+url.PathEscape(string(a.Item.Session)), betaSessions, "", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var session struct {
		Resources []struct {
			Type string `json:"type"`
			Mount
		} `json:"resources"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		return nil, fmt.Errorf("reading the session: %w", err)
	}
	var out []Mount
	for _, r := range session.Resources {
		if r.Type == "file" {
			out = append(out, r.Mount)
		}
	}
	return out, nil
}

// StageFiles downloads each of the session's files to where live's cloud mounts it: a mount_path
// under /mnt/session/uploads, or the file id there when it has none, read-only (IM-5), and returns
// the paths it wrote. Any failure fails the whole: a session does not run without its files.
func (a API) StageFiles(ctx context.Context, uploads string) (map[string]bool, error) {
	mounts, err := a.Mounts(ctx)
	if err != nil {
		return nil, err
	}
	staged := map[string]bool{}
	for _, m := range mounts {
		rel := strings.TrimPrefix(strings.TrimPrefix(m.MountPath, "/mnt/session/uploads"), "/")
		if rel == "" {
			rel = m.FileID
		}
		target := filepath.Join(uploads, rel)
		if !strings.HasPrefix(target, filepath.Clean(uploads)+string(filepath.Separator)) {
			return nil, fmt.Errorf("not staging %s: %s leaves the uploads directory", m.FileID, m.MountPath)
		}
		if err := a.download(ctx, m.FileID, target, 0o444); err != nil {
			return nil, err
		}
		staged[target] = true
	}
	return staged, nil
}

func (a API) download(ctx context.Context, fileID, target string, mode os.FileMode) error {
	resp, err := a.do(ctx, http.MethodGet, "/v1/files/"+url.PathEscape(fileID)+"/content", betaFiles, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

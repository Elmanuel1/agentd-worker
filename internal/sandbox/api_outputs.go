package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"time"
)

// Output is one of the session's saved outputs. Path is where under the outputs directory it was
// written, empty when it was saved without one.
type Output struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Path     string `json:"path"`
	// Scope is set on what a session saved, and absent on a file a client uploaded for it.
	Scope *struct{} `json:"scope"`
}

// errNoOutputsList is an agentd that does not let a session's token list its files.
var errNoOutputsList = errors.New("agentd does not list a session's outputs to its token")

// Outputs lists the session's saved outputs, newest first.
func (a API) Outputs(ctx context.Context) ([]Output, error) {
	var out []Output
	for query := "?limit=1000"; ; {
		resp, err := a.do(ctx, http.MethodGet, "/v1/files"+query, betaFiles, "", nil)
		// The token has just read the session, so a 401 here is about the route and not the token.
		if status := (*statusError)(nil); errors.As(err, &status) && status.code == http.StatusUnauthorized {
			return nil, errNoOutputsList
		}
		if err != nil {
			return nil, err
		}
		var page struct {
			Data    []Output `json:"data"`
			HasMore bool     `json:"has_more"`
			LastID  string   `json:"last_id"`
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("listing the session's outputs: %w", err)
		}
		for _, o := range page.Data {
			if o.Scope != nil {
				out = append(out, o)
			}
		}
		if !page.HasMore || page.LastID == "" {
			return out, nil
		}
		query = "?limit=1000&after_id=" + url.QueryEscape(page.LastID)
	}
}

// FetchOutput downloads one of the session's outputs to target, which the agent may change. A
// download cut short leaves no file, which the next start would take for the agent's own.
func (a API) FetchOutput(ctx context.Context, fileID, target string) error {
	resp, err := a.do(ctx, http.MethodGet, "/v1/files/"+url.PathEscape(fileID)+"/content", betaFiles, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return writeAtomic(target, resp.Body, 0o644, time.Now())
}

// SaveOutput uploads data as the session's output, written at rel under the outputs directory, and
// returns its id. agentd scopes a work token's upload to its session, names it by its base name
// (FO-2) and keeps rel for the session's own list.
func (a API) SaveOutput(ctx context.Context, rel string, data []byte) (string, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := w.WriteField("path", rel); err != nil {
		return "", err
	}
	part, err := w.CreateFormFile("file", path.Base(rel))
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	resp, err := a.do(ctx, http.MethodPost, "/v1/files", betaFiles, w.FormDataContentType(), &body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var file struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&file); err != nil || file.ID == "" {
		return "", fmt.Errorf("saving %s: the answer names no file id", rel)
	}
	return file.ID, nil
}

// DeleteOutput deletes one of the session's outputs; a session token may delete only its own.
func (a API) DeleteOutput(ctx context.Context, fileID string) error {
	resp, err := a.do(ctx, http.MethodDelete, "/v1/files/"+url.PathEscape(fileID), betaFiles, "", nil)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

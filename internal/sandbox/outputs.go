package sandbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// keepMarker keeps the image's outputs directory in git; it is not an output.
const keepMarker = ".keep"

// Outputs saves what a cloud session writes under its outputs directory as the session's outputs,
// as live's cloud keeps /mnt/session/outputs (agentd D24, FO-2). Each path keeps one output, its
// latest: a changed file is uploaded, then the output it replaces is deleted, so one always
// exists. A failed upload or delete is logged and tried again at the next sync.
type Outputs struct {
	Dir string
	// State, when set, is the file that records what has been saved, on a volume the next sandbox
	// keeps, so an output Kept restores is not saved a second time.
	State string
	API   interface {
		Outputs(ctx context.Context) ([]Output, error)
		FetchOutput(ctx context.Context, fileID, target string) error
		SaveOutput(ctx context.Context, rel string, data []byte) (string, error)
		DeleteOutput(ctx context.Context, fileID string) error
	}
	Log *slog.Logger

	mu    sync.Mutex
	saved map[string]saved // by path under Dir
	stale []string         // ids of replaced outputs still to delete
	dirty bool             // saved or stale changed since State was last written
	// inherited are the paths a previous sandbox saved. The first save of one here does not delete
	// that output: the file may have been restored from a copy older than it.
	inherited map[string]bool
}

type saved struct {
	Sum string `json:"sha256"`
	ID  string `json:"file_id"`
}

type outputsState struct {
	Saved map[string]saved `json:"saved"`
	Stale []string         `json:"stale"`
}

// Sync saves each new or changed file and deletes the outputs they replace.
func (o *Outputs) Sync(ctx context.Context) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.saved == nil {
		o.load()
	}
	err := filepath.WalkDir(o.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && path == o.Dir {
				return fs.SkipAll
			}
			return err
		}
		if !d.Type().IsRegular() || path == filepath.Join(o.Dir, keepMarker) || strings.HasPrefix(d.Name(), tempPrefix) {
			return nil
		}
		o.syncFile(ctx, path)
		return nil
	})
	if err != nil {
		o.Log.Warn("reading outputs", "dir", o.Dir, "error", err)
	}
	left := o.stale[:0]
	for _, id := range o.stale {
		if err := o.API.DeleteOutput(ctx, id); err != nil {
			o.Log.Warn("replaced output not deleted yet", "file_id", id, "error", err)
			left = append(left, id)
		}
	}
	o.dirty = o.dirty || len(left) != len(o.stale)
	o.stale = left
	if o.dirty {
		o.store()
	}
}

func (o *Outputs) load() {
	o.saved = map[string]saved{}
	if o.State == "" {
		return
	}
	st := outputsState{}
	data, err := os.ReadFile(o.State)
	if err == nil {
		err = json.Unmarshal(data, &st)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		o.Log.Warn("reading saved outputs", "path", o.State, "error", err)
	}
	if st.Saved != nil {
		o.saved = st.Saved
	}
	o.stale = st.Stale
	o.inherited = map[string]bool{}
	for key := range o.saved {
		o.inherited[key] = true
	}
}

func (o *Outputs) store() {
	if o.State == "" {
		return
	}
	data, err := json.Marshal(outputsState{Saved: o.saved, Stale: o.stale})
	if err == nil {
		err = writeAtomic(o.State, bytes.NewReader(data), 0o644, time.Now())
	}
	if err != nil {
		o.Log.Warn("recording saved outputs", "path", o.State, "error", err)
		return
	}
	o.dirty = false
}

// syncFile saves path when it is new or changed.
func (o *Outputs) syncFile(ctx context.Context, path string) {
	// One read serves both the hash and the upload, so the saved hash is of what was sent.
	data, err := os.ReadFile(path)
	if err != nil {
		o.Log.Warn("reading output", "path", path, "error", err)
		return
	}
	h := sha256.Sum256(data)
	sum := hex.EncodeToString(h[:])
	key, _ := filepath.Rel(o.Dir, path)
	last, had := o.saved[key]
	if had && last.Sum == sum {
		return
	}
	id, err := o.API.SaveOutput(ctx, filepath.ToSlash(key), data)
	if err != nil {
		o.Log.Warn("output not saved yet", "path", path, "error", err)
		return
	}
	o.saved[key] = saved{Sum: sum, ID: id}
	o.dirty = true
	if had && !o.inherited[key] {
		o.stale = append(o.stale, last.ID)
	}
	delete(o.inherited, key)
}

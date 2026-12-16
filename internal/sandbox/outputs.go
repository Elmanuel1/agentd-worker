package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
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
		SaveOutput(ctx context.Context, name string, data []byte) (string, error)
		DeleteOutput(ctx context.Context, fileID string) error
	}
	Log *slog.Logger

	mu    sync.Mutex
	saved map[string]saved // by path under Dir
	stale []string         // ids of replaced outputs still to delete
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
	before := len(o.stale)
	changed := false
	err := filepath.WalkDir(o.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && path == o.Dir {
				return fs.SkipAll
			}
			return err
		}
		if !d.Type().IsRegular() || path == filepath.Join(o.Dir, keepMarker) {
			return nil
		}
		changed = o.syncFile(ctx, path) || changed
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
	o.stale = left
	if changed || len(o.stale) != before {
		o.store()
	}
}

func (o *Outputs) load() {
	st := outputsState{Saved: map[string]saved{}}
	if o.State != "" {
		data, err := os.ReadFile(o.State)
		if err == nil {
			err = json.Unmarshal(data, &st)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			o.Log.Warn("reading saved outputs", "path", o.State, "error", err)
		}
		if st.Saved == nil {
			st.Saved = map[string]saved{}
		}
	}
	o.saved, o.stale = st.Saved, st.Stale
}

func (o *Outputs) store() {
	if o.State == "" {
		return
	}
	data, err := json.Marshal(outputsState{Saved: o.saved, Stale: o.stale})
	if err == nil {
		err = writeFileAtomic(o.State, data)
	}
	if err != nil {
		o.Log.Warn("recording saved outputs", "path", o.State, "error", err)
	}
}

// writeFileAtomic writes data to path through a temporary file renamed into place.
func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// syncFile saves path when it is new or changed, and says whether it did.
func (o *Outputs) syncFile(ctx context.Context, path string) bool {
	// One read serves both the hash and the upload, so the saved hash is of what was sent.
	data, err := os.ReadFile(path)
	if err != nil {
		o.Log.Warn("reading output", "path", path, "error", err)
		return false
	}
	h := sha256.Sum256(data)
	sum := hex.EncodeToString(h[:])
	key, _ := filepath.Rel(o.Dir, path)
	last, had := o.saved[key]
	if had && last.Sum == sum {
		return false
	}
	id, err := o.API.SaveOutput(ctx, filepath.Base(path), data)
	if err != nil {
		o.Log.Warn("output not saved yet", "path", path, "error", err)
		return false
	}
	o.saved[key] = saved{Sum: sum, ID: id}
	if had {
		o.stale = append(o.stale, last.ID)
	}
	return true
}

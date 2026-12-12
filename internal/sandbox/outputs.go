package sandbox

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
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
	API interface {
		SaveOutput(ctx context.Context, path string) (string, error)
		DeleteOutput(ctx context.Context, fileID string) error
	}
	Log *slog.Logger

	mu    sync.Mutex
	saved map[string]saved // by path
	stale []string         // ids of replaced outputs still to delete
}

type saved struct {
	sum [sha256.Size]byte
	id  string
}

// Sync saves each new or changed file and deletes the outputs they replace.
func (o *Outputs) Sync(ctx context.Context) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.saved == nil {
		o.saved = map[string]saved{}
	}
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
	o.stale = left
}

func (o *Outputs) syncFile(ctx context.Context, path string) {
	sum, err := fileSum(path)
	if err != nil {
		o.Log.Warn("reading output", "path", path, "error", err)
		return
	}
	last, had := o.saved[path]
	if had && last.sum == sum {
		return
	}
	id, err := o.API.SaveOutput(ctx, path)
	if err != nil {
		o.Log.Warn("output not saved yet", "path", path, "error", err)
		return
	}
	o.saved[path] = saved{sum: sum, id: id}
	if had {
		o.stale = append(o.stale, last.id)
	}
}

func fileSum(path string) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	f, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

// Every syncs every interval until ctx ends.
func (o *Outputs) Every(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			o.Sync(ctx)
		}
	}
}

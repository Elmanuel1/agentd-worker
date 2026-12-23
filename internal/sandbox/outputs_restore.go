package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Restore downloads the session's saved outputs into Dir when the volume holds no record of them:
// a new session's volume, which has none, or one made after the session's last volume was deleted.
// A path Dir already holds stays as it is and is saved again. Restore deletes no output: an older
// one of a path may be newer work than the volume's last copy (see inherited). Any failure fails the whole, as
// staging does: an agent that finds only some of its files would work from those.
func (o *Outputs) Restore(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, err := os.Stat(o.State); o.State == "" || !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	outputs, err := o.API.Outputs(ctx)
	if errors.Is(err, errNoOutputsList) {
		o.Log.Warn("saved outputs not restored", "error", err)
		return nil
	}
	if err != nil {
		return err
	}
	held, inherited := map[string]saved{}, map[string]bool{}
	// Newest first, so the first of a path is its latest.
	for _, out := range outputs {
		rel := out.Path
		if rel == "" {
			rel = out.Filename
		}
		rel = filepath.FromSlash(rel)
		if !filepath.IsLocal(rel) {
			o.Log.Warn("saved output not restored: it leaves the outputs directory", "file_id", out.ID, "path", rel)
			continue
		}
		if _, ok := held[rel]; ok {
			continue
		}
		sum, err := o.fetch(ctx, out.ID, filepath.Join(o.Dir, rel))
		if err != nil {
			return fmt.Errorf("restoring %s: %w", rel, err)
		}
		held[rel] = saved{Sum: sum, ID: out.ID}
		// Without a path it may be another directory's file, so it too outlives its replacement.
		if sum == "" || out.Path == "" {
			inherited[rel] = true
		}
	}
	// The first Sync writes the record, after Kept's: written here, before the volume holds the files,
	// it would keep the next sandbox from restoring them if this one is lost.
	o.saved, o.inherited, o.dirty = held, inherited, true
	if len(held) > 0 {
		o.Log.Info("saved outputs restored", "files", len(held))
	}
	return nil
}

// fetch downloads an output to target and returns its hash, or none when target is
// already there, or cannot be: a newer output is a file where this one needs a directory.
func (o *Outputs) fetch(ctx context.Context, id, target string) (string, error) {
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err := o.API.FetchOutput(ctx, id, target); err != nil {
		return "", err
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:]), nil
}

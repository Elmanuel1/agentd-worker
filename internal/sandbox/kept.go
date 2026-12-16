package sandbox

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// Kept keeps a copy of the session's directory where it outlives the sandbox. /mnt/session goes
// with its sandbox: on EKS its writable paths are the pod's emptyDirs, which go when the chart
// deletes an idle sandbox's pod, and on Docker and Fargate it is the container's own file system.
// Only the session's /workspace volume is there for the next sandbox (D2, D5), so the copy lives
// on it.
type Kept struct {
	Dir   string
	Store string
	// Staged are the files staging writes at every start; they are not copied.
	Staged map[string]bool
	Log    *slog.Logger

	held map[string]bool // paths Restore could not write back, which Sync keeps in the copy until Dir has them
}

// tempPrefix names the temporary files a copy writes. A copy stopped mid-write leaves one; no copy
// and no output takes it, and Sync removes it from the store.
const tempPrefix = ".kept-"

// Restore copies the kept files back into Dir at the paths Dir does not hold. A path Dir holds,
// such as a file staging wrote, is newer than its copy and stays as it is.
func (k *Kept) Restore() {
	k.held = map[string]bool{}
	for rel, failed := range k.copyTree(k.Store, k.Dir, false) {
		if failed {
			k.held[rel] = true
		}
	}
}

// holdsUnder is whether a held path lies below rel, so rel must not go from the copy.
func (k *Kept) holdsUnder(rel string) bool {
	for h := range k.held {
		if rel == "." || strings.HasPrefix(h, rel+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// holdsAt is whether rel is held, lies inside a held path (the root "." holds every path), or has
// a held path below it.
func (k *Kept) holdsAt(rel string) bool {
	for h := range k.held {
		if h == rel || h == "." || strings.HasPrefix(rel, h+string(filepath.Separator)) {
			return true
		}
	}
	return k.holdsUnder(rel)
}

// Sync updates the copy to match Dir: new and changed files are copied and removed ones removed.
func (k *Kept) Sync(context.Context) {
	seen := k.copyTree(k.Dir, k.Store, true)
	if seen == nil {
		return
	}
	err := filepath.WalkDir(k.Store, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(k.Store, path)
		unread, ok := seen[rel]
		if ok && unread || k.held[rel] {
			return skip(d)
		}
		if ok || k.holdsUnder(rel) {
			return nil
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		return skip(d)
	})
	if err != nil {
		k.Log.Warn("removing from the kept session files", "dir", k.Store, "error", err)
	}
}

// copyTree copies the directories and regular files under from to the same paths under to, and
// leaves out the staged paths and temporary files. With overwrite it replaces a path that differs;
// without, it writes only paths to does not hold. It returns the paths it found under from, true
// for those it could not read or write, or nil when from cannot be read.
func (k *Kept) copyTree(from, to string, overwrite bool) map[string]bool {
	seen := map[string]bool{}
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil && path == from {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		// A path that cannot be read now keeps its last copy, a directory with all under it.
		if err != nil {
			seen[rel] = true
			k.Log.Warn("reading session files", "path", path, "error", err)
			return nil
		}
		target := filepath.Join(to, rel)
		if k.Staged[path] || strings.HasPrefix(d.Name(), tempPrefix) {
			return skip(d)
		}
		have, err := os.Lstat(target)
		if err == nil && !overwrite && !(have.IsDir() && d.IsDir()) {
			return skip(d)
		}
		// A path whose copy fails keeps what to held before, a directory with all under it.
		seen[rel] = true
		// A directory never replaces a held file of the copy, nor one inside a held directory.
		if overwrite && d.IsDir() && have != nil && !have.IsDir() && k.holdsAt(rel) {
			return fs.SkipDir
		}
		if d.IsDir() && k.makeDir(target) != nil {
			return fs.SkipDir
		}
		if d.IsDir() {
			seen[rel] = false
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		// A file never replaces a directory of the copy that is held, inside a held one, or above one.
		if overwrite && have != nil && have.IsDir() && k.holdsAt(rel) {
			return nil
		}
		if err := copyFile(path, target); err != nil {
			k.Log.Warn("copying session files", "path", path, "error", err)
			return nil
		}
		seen[rel] = false
		delete(k.held, rel)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		k.Log.Warn("reading session files", "dir", from, "error", err)
		return nil
	}
	return seen
}

// skip leaves out the entry d, and all under it when it is a directory.
func skip(d fs.DirEntry) error {
	if d.IsDir() {
		return fs.SkipDir
	}
	return nil
}

// makeDir makes the directory target, in place of a file a path held before.
func (k *Kept) makeDir(target string) error {
	if info, err := os.Lstat(target); err == nil && !info.IsDir() {
		_ = os.Remove(target)
	}
	err := os.MkdirAll(target, 0o755)
	if err != nil {
		k.Log.Warn("copying session files", "path", target, "error", err)
	}
	return err
}

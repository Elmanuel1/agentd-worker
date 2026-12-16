package sandbox

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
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
}

// tempPrefix names the temporary files a copy writes. A copy stopped mid-write leaves one; no copy
// and no output takes it, and Sync removes it from the store.
const tempPrefix = ".kept-"

// Restore copies the kept files back into Dir at the paths Dir does not hold. A path Dir holds,
// such as a file staging wrote, is newer than its copy and stays as it is.
func (k *Kept) Restore() {
	k.copyTree(k.Store, k.Dir, false)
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
		if ok && unread && d.IsDir() {
			return fs.SkipDir
		}
		if ok {
			return nil
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		k.Log.Warn("removing from the kept session files", "dir", k.Store, "error", err)
	}
}

// copyTree copies the directories and regular files under from to the same paths under to, and
// leaves out the staged paths and temporary files. With overwrite it replaces a path that differs;
// without, it writes only paths to does not hold. It returns the paths it found under from, true
// for those it could not read, or nil when from cannot be read.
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
		seen[rel] = false
		if d.IsDir() {
			return k.makeDir(target)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if err := copyFile(path, target); err != nil {
			k.Log.Warn("copying session files", "path", path, "error", err)
		}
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
	if err := os.MkdirAll(target, 0o755); err != nil {
		k.Log.Warn("copying session files", "path", target, "error", err)
		return fs.SkipDir
	}
	return nil
}

// copyFile copies src to dst, keeping src's mode and modification time, which is how the next copy
// tells dst unchanged.
func copyFile(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	have, err := os.Lstat(dst)
	if err == nil && have.Mode().IsRegular() && have.Size() == info.Size() && have.ModTime().Equal(info.ModTime()) {
		return nil
	}
	if err == nil && have.IsDir() {
		_ = os.RemoveAll(dst)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeAtomic(dst, in, info.Mode().Perm(), info.ModTime())
}

// writeAtomic writes r to dst through a temporary file renamed into place, so a sandbox stopped
// mid-write leaves the last whole file.
func writeAtomic(dst string, r io.Reader, mode fs.FileMode, mtime time.Time) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), tempPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	if err := os.Chtimes(tmp.Name(), mtime, mtime); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

package sandbox

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// copyFile copies src to dst, keeping src's mode and modification time, which is how the next copy
// tells dst unchanged.
func copyFile(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if have, err := os.Lstat(dst); err == nil && unchanged(have, info) {
		return nil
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
	// A directory the path held before goes only once its replacement is whole.
	if have, err := os.Lstat(dst); err == nil && have.IsDir() {
		_ = os.RemoveAll(dst)
	}
	return os.Rename(tmp.Name(), dst)
}

// unchanged is whether have, a copy, still matches info, its source.
func unchanged(have, info fs.FileInfo) bool {
	return have.Mode().IsRegular() && have.Mode().Perm() == info.Mode().Perm() &&
		have.Size() == info.Size() && have.ModTime().Equal(info.ModTime())
}

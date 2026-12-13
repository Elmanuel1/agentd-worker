package sandbox

import (
	"os"
	"path/filepath"
)

// MakeDir makes dir a directory the worker can write. Anthropic's chart runs the worker with a
// read-only root filesystem, so the image points /mnt/session's uploads and outputs at a writable
// mount (/tmp) by symlink: MakeDir creates a symlink's target, which starts empty with each pod.
func MakeDir(dir string) error {
	if target, err := os.Readlink(dir); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(dir), target)
		}
		return os.MkdirAll(target, 0o755)
	}
	return os.MkdirAll(dir, 0o755)
}

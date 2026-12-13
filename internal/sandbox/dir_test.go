package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// The image's /mnt/session is read-only in the pod, and its uploads and outputs link to /tmp,
// which starts empty: MakeDir creates the link's target and leaves the read-only directory alone.
func TestMakeDirCreatesASymlinksTargetUnderAReadOnlyParent(t *testing.T) {
	root := t.TempDir()
	session, tmp := filepath.Join(root, "session"), filepath.Join(root, "tmp")
	if err := os.Mkdir(session, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(tmp, "session", "uploads"), filepath.Join(session, "uploads")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(session, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(session, 0o755) })
	dir := filepath.Join(session, "uploads")
	if err := MakeDir(dir); err != nil {
		t.Fatalf("MakeDir = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blocks.json"), []byte("b"), 0o444); err != nil {
		t.Errorf("writing through the link: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "session", "uploads", "blocks.json")); err != nil {
		t.Errorf("the file is not in the link's target: %v", err)
	}
}

func TestMakeDirMakesAPlainDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	if err := MakeDir(dir); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Errorf("stat = %v, %v", fi, err)
	}
}

package sandbox

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestKeptSyncFollowsChangesAndRemovals(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	k := &Kept{Dir: dir, Store: store, Log: slog.New(slog.DiscardHandler)}
	write(t, filepath.Join(dir, "outputs", "a.txt"), "one")
	write(t, filepath.Join(dir, "outputs", "old", "b.txt"), "b")
	k.Sync(context.Background())
	write(t, filepath.Join(dir, "outputs", "a.txt"), "two!")
	if err := os.RemoveAll(filepath.Join(dir, "outputs", "old")); err != nil {
		t.Fatal(err)
	}
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "a.txt")); got != "two!" {
		t.Errorf("a.txt = %q, want the changed two!", got)
	}
	if _, err := os.Stat(filepath.Join(store, "outputs", "old")); !os.IsNotExist(err) {
		t.Errorf("removed directory still kept: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(store, "outputs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("kept %v, want only a.txt and no temporary file", entries)
	}
}

func TestKeptWithNothingKeptRestoresNothing(t *testing.T) {
	dir := t.TempDir()
	k := &Kept{Dir: dir, Store: filepath.Join(t.TempDir(), "missing"), Log: slog.New(slog.DiscardHandler)}
	k.Restore()
	k.Sync(context.Background())
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("dir = %v, %v, want empty", entries, err)
	}
}

func TestKeptLeavesStagedFilesOut(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	staged := filepath.Join(dir, "uploads", "spec.pdf")
	write(t, staged, "mounted")
	write(t, filepath.Join(store, "uploads", "spec.pdf"), "kept before")
	write(t, filepath.Join(dir, "uploads", "notes.txt"), "note")
	k := &Kept{Dir: dir, Store: store, Staged: map[string]bool{staged: true}, Log: slog.New(slog.DiscardHandler)}
	k.Sync(context.Background())
	if _, err := os.Stat(filepath.Join(store, "uploads", "spec.pdf")); !os.IsNotExist(err) {
		t.Errorf("staged file kept: %v, want it left to staging", err)
	}
	if got := read(t, filepath.Join(store, "uploads", "notes.txt")); got != "note" {
		t.Errorf("notes.txt = %q, want note", got)
	}
}

func TestKeptKeepsTheCopyOfADirectoryItCannotRead(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	locked := filepath.Join(dir, "outputs", "locked")
	write(t, filepath.Join(locked, "a.txt"), "a")
	k := &Kept{Dir: dir, Store: store, Log: slog.New(slog.DiscardHandler)}
	k.Sync(context.Background())
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "locked", "a.txt")); got != "a" {
		t.Errorf("a.txt = %q, want the last copy kept", got)
	}
}

func TestKeptFollowsAPathThatChangesKind(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	k := &Kept{Dir: dir, Store: store, Log: slog.New(slog.DiscardHandler)}
	write(t, filepath.Join(dir, "outputs", "x"), "file")
	write(t, filepath.Join(dir, "outputs", "y", "in.txt"), "in")
	k.Sync(context.Background())
	if err := os.RemoveAll(filepath.Join(dir, "outputs")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "outputs", "x", "in.txt"), "now a directory")
	write(t, filepath.Join(dir, "outputs", "y"), "now a file")
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "x", "in.txt")); got != "now a directory" {
		t.Errorf("x/in.txt = %q", got)
	}
	if got := read(t, filepath.Join(store, "outputs", "y")); got != "now a file" {
		t.Errorf("y = %q", got)
	}
}

func TestKeptRestoreLeavesAStagedFileWhereTheCopyHasADirectory(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	staged := filepath.Join(dir, "uploads", "x")
	write(t, staged, "mounted")
	write(t, filepath.Join(store, "uploads", "x", "old.txt"), "old")
	k := &Kept{Dir: dir, Store: store, Staged: map[string]bool{staged: true}, Log: slog.New(slog.DiscardHandler)}
	k.Restore()
	if got := read(t, staged); got != "mounted" {
		t.Errorf("uploads/x = %q, want the staged file", got)
	}
}

// TestKeptRestoreLeavesWhatDirHolds holds that /mnt/session is newer than its copy: a file there
// is not reverted, and a staged file under a path the copy holds as a file is not removed.
func TestKeptRestoreLeavesWhatDirHolds(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	write(t, filepath.Join(store, "outputs", "result.json"), "older")
	write(t, filepath.Join(dir, "outputs", "result.json"), "newer work")
	write(t, filepath.Join(store, "uploads", "x"), "kept file")
	staged := filepath.Join(dir, "uploads", "x", "a.txt")
	write(t, staged, "mounted")
	write(t, filepath.Join(store, "outputs", "other.json"), "kept")
	k := &Kept{Dir: dir, Store: store, Staged: map[string]bool{staged: true}, Log: slog.New(slog.DiscardHandler)}
	k.Restore()
	for path, want := range map[string]string{
		"outputs/result.json": "newer work",
		"uploads/x/a.txt":     "mounted",
		"outputs/other.json":  "kept",
	} {
		if got := read(t, filepath.Join(dir, path)); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
}

func TestKeptHoldsWhatRestoreCouldNotWriteBack(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	write(t, filepath.Join(store, "outputs", "notes.txt"), "kept")
	if err := os.MkdirAll(filepath.Join(dir, "outputs"), 0o555); err != nil {
		t.Fatal(err)
	}
	k := &Kept{Dir: dir, Store: store, Log: slog.New(slog.DiscardHandler)}
	k.Restore()
	if err := os.Chmod(filepath.Join(dir, "outputs"), 0o755); err != nil {
		t.Fatal(err)
	}
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "notes.txt")); got != "kept" {
		t.Errorf("notes.txt = %q, want the copy held", got)
	}
}

func TestKeptSyncKeepsADirectoryUntilItsReplacementIsCopied(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	k := &Kept{Dir: dir, Store: store, Log: slog.New(slog.DiscardHandler)}
	write(t, filepath.Join(dir, "outputs", "x", "in.txt"), "in")
	k.Sync(context.Background())
	if err := os.RemoveAll(filepath.Join(dir, "outputs", "x")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "outputs", "x"), "unreadable")
	if err := os.Chmod(filepath.Join(dir, "outputs", "x"), 0o000); err != nil {
		t.Fatal(err)
	}
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "x", "in.txt")); got != "in" {
		t.Errorf("x/in.txt = %q, want the directory kept", got)
	}
}

func TestKeptSyncCopiesAPermissionChange(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	k := &Kept{Dir: dir, Store: store, Log: slog.New(slog.DiscardHandler)}
	script := filepath.Join(dir, "outputs", "run.sh")
	write(t, script, "echo")
	k.Sync(context.Background())
	if err := os.Chmod(script, 0o700); err != nil {
		t.Fatal(err)
	}
	k.Sync(context.Background())
	info, err := os.Stat(filepath.Join(store, "outputs", "run.sh"))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("copy = %v, %v, want mode 0700", info, err)
	}
}

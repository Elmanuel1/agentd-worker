package sandbox

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// restoreIntoReadOnly restores a copy holding outputs/sub/notes.txt into a Dir whose outputs
// cannot be written, so Restore cannot make outputs/sub, then lets the worker write outputs again.
func restoreIntoReadOnly(t *testing.T) (k *Kept, dir, store string) {
	dir, store = t.TempDir(), t.TempDir()
	write(t, filepath.Join(store, "outputs", "sub", "notes.txt"), "kept")
	if err := os.MkdirAll(filepath.Join(dir, "outputs"), 0o555); err != nil {
		t.Fatal(err)
	}
	k = &Kept{Dir: dir, Store: store, Log: slog.New(slog.DiscardHandler)}
	k.Restore()
	if err := os.Chmod(filepath.Join(dir, "outputs"), 0o755); err != nil {
		t.Fatal(err)
	}
	return k, dir, store
}

func TestKeptHoldsADirectoryRestoreCouldNotMakeWhenItsParentGoes(t *testing.T) {
	k, dir, store := restoreIntoReadOnly(t)
	if err := os.RemoveAll(filepath.Join(dir, "outputs")); err != nil {
		t.Fatal(err)
	}
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "sub", "notes.txt")); got != "kept" {
		t.Errorf("notes.txt = %q, want the copy held", got)
	}
}

func TestKeptDoesNotReplaceAHeldDirectoryWithAFile(t *testing.T) {
	k, dir, store := restoreIntoReadOnly(t)
	write(t, filepath.Join(dir, "outputs", "sub"), "a file")
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "sub", "notes.txt")); got != "kept" {
		t.Errorf("notes.txt = %q, want the copy held", got)
	}
}

func TestKeptDoesNotReplaceADirectoryInsideAHeldOneWithAFile(t *testing.T) {
	dir, store := t.TempDir(), t.TempDir()
	write(t, filepath.Join(store, "outputs", "sub", "nested", "notes.txt"), "kept")
	if err := os.MkdirAll(filepath.Join(dir, "outputs"), 0o555); err != nil {
		t.Fatal(err)
	}
	k := &Kept{Dir: dir, Store: store, Log: slog.New(slog.DiscardHandler)}
	k.Restore()
	if err := os.Chmod(filepath.Join(dir, "outputs"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "outputs", "sub", "nested"), "a file")
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "sub", "nested", "notes.txt")); got != "kept" {
		t.Errorf("notes.txt = %q, want the copy held", got)
	}
}

func TestKeptDoesNotReplaceAHeldFileWithADirectory(t *testing.T) {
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
	write(t, filepath.Join(dir, "outputs", "notes.txt", "inside.txt"), "new")
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "notes.txt")); got != "kept" {
		t.Errorf("notes.txt = %q, want the held file", got)
	}
}

func TestKeptHoldsTheWholeCopyWhenRestoreCannotMakeDir(t *testing.T) {
	parent, store := t.TempDir(), t.TempDir()
	write(t, filepath.Join(store, "outputs", "notes.txt"), "kept")
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "session")
	k := &Kept{Dir: dir, Store: store, Log: slog.New(slog.DiscardHandler)}
	k.Restore()
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "outputs"), "a file")
	k.Sync(context.Background())
	if got := read(t, filepath.Join(store, "outputs", "notes.txt")); got != "kept" {
		t.Errorf("notes.txt = %q, want the copy held", got)
	}
}

func TestKeptLetsAHeldFileGoOnceDirHasItAndRemovesIt(t *testing.T) {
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
	notes := filepath.Join(dir, "outputs", "notes.txt")
	write(t, notes, "new")
	k.Sync(context.Background())
	if err := os.Remove(notes); err != nil {
		t.Fatal(err)
	}
	k.Sync(context.Background())
	if _, err := os.Stat(filepath.Join(store, "outputs", "notes.txt")); !os.IsNotExist(err) {
		t.Errorf("notes.txt still kept after Dir had it and removed it: %v", err)
	}
}

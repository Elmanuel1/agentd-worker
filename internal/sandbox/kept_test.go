package sandbox

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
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

// sandboxFiles is one sandbox's /mnt/session, with the files staging wrote, and the session's
// volume, which outlives it.
func sandboxFiles(dir, volume string, api *fakeOutputs, staged ...string) (*Kept, *Outputs) {
	log := slog.New(slog.DiscardHandler)
	set := map[string]bool{}
	for _, rel := range staged {
		set[filepath.Join(dir, rel)] = true
	}
	kept := &Kept{Dir: dir, Store: filepath.Join(volume, "session"), Staged: set, Log: log}
	outputs := &Outputs{Dir: filepath.Join(dir, "outputs"), State: filepath.Join(volume, "outputs.json"), API: api, Log: log}
	return kept, outputs
}

// TestSessionFilesOutliveAnIdleSandbox holds the restart: a new sandbox of the session starts with an
// empty /mnt/session and the same volume, gets every file back, and saves no output again.
func TestSessionFilesOutliveAnIdleSandbox(t *testing.T) {
	ctx := context.Background()
	volume, api := t.TempDir(), &fakeOutputs{}

	first := t.TempDir()
	write(t, filepath.Join(first, "outputs", "u0", "result.json"), `{"name":"x"}`)
	write(t, filepath.Join(first, "outputs", "u0", "verify", "bid-extractor.json"), "work")
	write(t, filepath.Join(first, "uploads", "notes.txt"), "agent's note")
	write(t, filepath.Join(first, "uploads", "staged.txt"), "staged first")
	if err := os.Chmod(filepath.Join(first, "uploads", "staged.txt"), 0o444); err != nil {
		t.Fatal(err)
	}
	kept, outputs := sandboxFiles(first, volume, api, "uploads/staged.txt")
	kept.Sync(ctx)
	outputs.Sync(ctx)
	saves := slices.Clone(api.log)

	second := t.TempDir()
	write(t, filepath.Join(second, "uploads", "staged.txt"), "staged again")
	if err := os.Chmod(filepath.Join(second, "uploads", "staged.txt"), 0o444); err != nil {
		t.Fatal(err)
	}
	kept, outputs = sandboxFiles(second, volume, api, "uploads/staged.txt")
	kept.Restore()
	outputs.Sync(ctx)

	for path, want := range map[string]string{
		"outputs/u0/result.json":               `{"name":"x"}`,
		"outputs/u0/verify/bid-extractor.json": "work",
		"uploads/notes.txt":                    "agent's note",
		"uploads/staged.txt":                   "staged again",
	} {
		if got := read(t, filepath.Join(second, path)); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	if !slices.Equal(api.log, saves) {
		t.Fatalf("saves after the restart = %v, want none beyond %v", api.log[len(saves):], saves)
	}
	write(t, filepath.Join(second, "outputs", "u0", "result.json"), `{"name":"y"}`)
	outputs.Sync(ctx)
	if want := append(saves, "save result.json file_3", "delete file_1"); !slices.Equal(api.log, want) {
		t.Fatalf("log = %v, want %v (a restored output changed after the restart replaces its saved one)", api.log, want)
	}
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

// TestKeptTakesNoTemporaryFileAStoppedCopyLeft holds tempPrefix: a temporary file is neither
// restored nor saved as an output, and Sync clears it from the store.
func TestKeptTakesNoTemporaryFileAStoppedCopyLeft(t *testing.T) {
	ctx := context.Background()
	volume, api := t.TempDir(), &fakeOutputs{}
	dir := t.TempDir()
	write(t, filepath.Join(volume, "session", "outputs", ".kept-123"), "half")
	write(t, filepath.Join(volume, "session", "outputs", "result.json"), "{}")
	write(t, filepath.Join(dir, "outputs", ".kept-456"), "half")
	kept, outputs := sandboxFiles(dir, volume, api)
	kept.Restore()
	kept.Sync(ctx)
	outputs.Sync(ctx)
	if _, err := os.Stat(filepath.Join(dir, "outputs", ".kept-123")); !os.IsNotExist(err) {
		t.Errorf("temporary file restored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(volume, "session", "outputs", ".kept-123")); !os.IsNotExist(err) {
		t.Errorf("temporary file still in the store: %v", err)
	}
	if want := []string{"save result.json file_1"}; !slices.Equal(api.log, want) {
		t.Errorf("log = %v, want %v", api.log, want)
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

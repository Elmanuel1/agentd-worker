package sandbox

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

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

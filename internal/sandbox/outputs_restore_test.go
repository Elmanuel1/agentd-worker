package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestSessionOutputsOutliveTheirVolume holds the restart after the session's volume was deleted: a
// new sandbox gets every output back at its path, saves none of them again, and replaces the one it
// changes.
func TestSessionOutputsOutliveTheirVolume(t *testing.T) {
	ctx, api, first := context.Background(), &fakeOutputs{}, t.TempDir()
	write(t, filepath.Join(first, "outputs", "u0", "result.json"), "first upload")
	write(t, filepath.Join(first, "outputs", "u1", "result.json"), "second upload")
	_, outputs := sandboxFiles(first, t.TempDir(), api)
	outputs.Sync(ctx)
	api.log = nil

	second := t.TempDir()
	kept, outputs := sandboxFiles(second, t.TempDir(), api)
	kept.Restore()
	if err := outputs.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"u0/result.json": "first upload", "u1/result.json": "second upload"} {
		if got := read(t, filepath.Join(second, "outputs", path)); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	outputs.Sync(ctx)
	if len(api.log) != 0 {
		t.Fatalf("log = %v, want nothing saved again", api.log)
	}
	write(t, filepath.Join(second, "outputs", "u0", "result.json"), "corrected")
	outputs.Sync(ctx)
	if want := []string{"save u0/result.json file_3", "delete file_1"}; !slices.Equal(api.log, want) {
		t.Fatalf("log = %v, want %v", api.log, want)
	}
}

func TestOutputsRestoreTakesTheLatestOfEachPath(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	api := &fakeOutputs{
		held: []Output{
			{ID: "new", Path: "u0/a.json"}, {ID: "old", Path: "u0/a.json"},
			{ID: "file", Path: "b"}, {ID: "under", Path: "b/c.json"},
			{ID: "named", Filename: "d.json"}, {ID: "namesake", Filename: "d.json"},
			{ID: "outside", Filename: ".."},
		},
		content: map[string]string{"new": "new", "old": "old", "file": "b", "named": "d"},
	}
	_, outputs := sandboxFiles(dir, t.TempDir(), api)
	if err := outputs.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"u0/a.json": "new", "b": "b", "d.json": "d"} {
		if got := read(t, filepath.Join(dir, "outputs", path)); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	outputs.Sync(ctx)
	if len(api.log) != 0 {
		t.Fatalf("log = %v, want no output saved or deleted", api.log)
	}
	write(t, filepath.Join(dir, "outputs", "d.json"), "changed")
	outputs.Sync(ctx)
	if want := []string{"save d.json file_1"}; !slices.Equal(api.log, want) {
		t.Fatalf("log = %v, want %v (one saved without a path may be another directory's)", api.log, want)
	}
}

// TestOutputsRestoreLeavesTheVolumesFiles holds that the volume wins: its record means nothing is
// fetched, and without one a file it gave back is saved beside the output, which may be newer.
func TestOutputsRestoreLeavesTheVolumesFiles(t *testing.T) {
	ctx, dir, volume := context.Background(), t.TempDir(), t.TempDir()
	api := &fakeOutputs{held: []Output{{ID: "saved", Path: "a.txt"}}, content: map[string]string{"saved": "agentd's"}}
	write(t, filepath.Join(dir, "outputs", "a.txt"), "the volume's")
	_, outputs := sandboxFiles(dir, volume, api)
	if err := outputs.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	outputs.Sync(ctx)
	if want := []string{"save a.txt file_1"}; !slices.Equal(api.log, want) {
		t.Fatalf("log = %v, want %v", api.log, want)
	}
	_, outputs = sandboxFiles(t.TempDir(), volume, api)
	api.listErr = os.ErrDeadlineExceeded
	if err := outputs.Restore(ctx); err != nil {
		t.Fatalf("Restore = %v, want no call: the volume has a record", err)
	}
}

func TestOutputsRestoreFailsWhole(t *testing.T) {
	ctx := context.Background()
	api := &fakeOutputs{held: []Output{{ID: "a", Path: "a.txt"}}, fail: true}
	_, outputs := sandboxFiles(t.TempDir(), t.TempDir(), api)
	if err := outputs.Restore(ctx); err == nil {
		t.Error("a failed download did not fail the restore")
	}
	api.listErr = errNoOutputsList
	if err := outputs.Restore(ctx); err != nil {
		t.Errorf("Restore = %v, want an agentd without the list to start the session", err)
	}
}

// TestOutputsRestoreRunsAgainUntilTheVolumeHoldsTheFiles holds a sandbox lost between its restore and
// its first sync: the next one, on the same volume, still gets the files.
func TestOutputsRestoreRunsAgainUntilTheVolumeHoldsTheFiles(t *testing.T) {
	ctx, volume := context.Background(), t.TempDir()
	api := &fakeOutputs{held: []Output{{ID: "a", Path: "u0/a.txt"}}, content: map[string]string{"a": "whole"}}
	_, lost := sandboxFiles(t.TempDir(), volume, api)
	if err := lost.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	synced := t.TempDir()
	kept, outputs := sandboxFiles(synced, volume, api)
	kept.Restore()
	if err := outputs.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(synced, "outputs", "u0", "a.txt")); got != "whole" {
		t.Fatalf("a.txt = %q after a sandbox lost before its first sync", got)
	}
	kept.Sync(ctx)
	outputs.Sync(ctx)

	last := t.TempDir()
	api.listErr = os.ErrDeadlineExceeded
	kept, outputs = sandboxFiles(last, volume, api)
	kept.Restore()
	if err := outputs.Restore(ctx); err != nil {
		t.Fatalf("Restore = %v, want no call: the volume holds the files", err)
	}
	outputs.Sync(ctx)
	if got := read(t, filepath.Join(last, "outputs", "u0", "a.txt")); got != "whole" || len(api.log) != 0 {
		t.Fatalf("a.txt = %q, log = %v, want it from the volume and nothing saved again", got, api.log)
	}
}

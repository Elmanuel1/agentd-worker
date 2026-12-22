package sandbox

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// fakeOutputs records saves and deletes in order, failing them while fail is set, and serves the
// outputs it holds.
type fakeOutputs struct {
	held        []Output // newest first
	content     map[string]string
	listErr     error
	log         []string
	n           int
	fail        bool
	failDeletes bool
}

func (f *fakeOutputs) Outputs(context.Context) ([]Output, error) { return f.held, f.listErr }

func (f *fakeOutputs) FetchOutput(_ context.Context, id, target string) error {
	if f.fail {
		return errors.New("down")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, []byte(f.content[id]), 0o600)
}

func (f *fakeOutputs) SaveOutput(_ context.Context, rel string, data []byte) (string, error) {
	if f.fail {
		return "", errors.New("down")
	}
	f.n++
	id := "file_" + string(rune('0'+f.n))
	f.log = append(f.log, "save "+rel+" "+id)
	f.held = append([]Output{{ID: id, Filename: filepath.Base(rel), Path: rel}}, f.held...)
	if f.content == nil {
		f.content = map[string]string{}
	}
	f.content[id] = string(data)
	return id, nil
}

func (f *fakeOutputs) DeleteOutput(_ context.Context, id string) error {
	if f.fail || f.failDeletes {
		return errors.New("down")
	}
	f.log = append(f.log, "delete "+id)
	f.held = slices.DeleteFunc(f.held, func(o Output) bool { return o.ID == id })
	return nil
}

func write(t *testing.T, path, v string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(v), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOutputsKeepsOnePerPathTheLatest(t *testing.T) {
	dir := t.TempDir()
	api := &fakeOutputs{}
	o := &Outputs{Dir: dir, API: api, Log: slog.New(slog.DiscardHandler)}
	write(t, filepath.Join(dir, keepMarker), "")
	write(t, filepath.Join(dir, "a.txt"), "one")
	write(t, filepath.Join(dir, "sub", "b.txt"), "b")
	o.Sync(context.Background())
	o.Sync(context.Background()) // nothing changed: nothing sent
	write(t, filepath.Join(dir, "a.txt"), "two")
	o.Sync(context.Background())
	want := []string{"save a.txt file_1", "save sub/b.txt file_2", "save a.txt file_3", "delete file_1"}
	if !slices.Equal(api.log, want) {
		t.Fatalf("log = %v, want %v (the new a.txt saved before the old one is deleted, .keep never)", api.log, want)
	}
}

func TestOutputsRetriesWhatFailed(t *testing.T) {
	dir := t.TempDir()
	api := &fakeOutputs{}
	o := &Outputs{Dir: dir, API: api, Log: slog.New(slog.DiscardHandler)}
	write(t, filepath.Join(dir, "a.txt"), "one")
	o.Sync(context.Background())
	write(t, filepath.Join(dir, "a.txt"), "two")
	api.fail = true
	o.Sync(context.Background())
	api.fail = false
	o.Sync(context.Background())
	want := []string{"save a.txt file_1", "save a.txt file_2", "delete file_1"}
	if !slices.Equal(api.log, want) {
		t.Fatalf("log = %v, want %v", api.log, want)
	}
}

func TestOutputsWithNoDirectorySendsNothing(t *testing.T) {
	api := &fakeOutputs{}
	o := &Outputs{Dir: filepath.Join(t.TempDir(), "missing"), API: api, Log: slog.New(slog.DiscardHandler)}
	o.Sync(context.Background())
	if len(api.log) != 0 {
		t.Fatalf("log = %v", api.log)
	}
}

// TestOutputsDeletesAReplacedOutputFromTheNextSandbox holds the record's stale ids: a delete that
// failed in one sandbox is done by the next.
func TestOutputsDeletesAReplacedOutputFromTheNextSandbox(t *testing.T) {
	dir, state := t.TempDir(), filepath.Join(t.TempDir(), "outputs.json")
	api := &fakeOutputs{}
	first := &Outputs{Dir: dir, State: state, API: api, Log: slog.New(slog.DiscardHandler)}
	write(t, filepath.Join(dir, "a.txt"), "one")
	first.Sync(context.Background())
	write(t, filepath.Join(dir, "a.txt"), "two")
	api.failDeletes = true
	first.Sync(context.Background())
	api.log, api.failDeletes = nil, false
	second := &Outputs{Dir: dir, State: state, API: api, Log: slog.New(slog.DiscardHandler)}
	second.Sync(context.Background())
	if want := []string{"delete file_1"}; !slices.Equal(api.log, want) {
		t.Fatalf("log = %v, want %v (no save again, the replaced output deleted)", api.log, want)
	}
}

func TestOutputsWritesItsRecordOnceItCan(t *testing.T) {
	dir, volume := t.TempDir(), t.TempDir()
	state := filepath.Join(volume, "agentd", "outputs.json")
	if err := os.Chmod(volume, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(volume, 0o755) })
	api := &fakeOutputs{}
	o := &Outputs{Dir: dir, State: state, API: api, Log: slog.New(slog.DiscardHandler)}
	write(t, filepath.Join(dir, "a.txt"), "one")
	o.Sync(context.Background())
	if err := os.Chmod(volume, 0o755); err != nil {
		t.Fatal(err)
	}
	o.Sync(context.Background())
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("record not written once it could be: %v", err)
	}
	if want := []string{"save a.txt file_1"}; !slices.Equal(api.log, want) {
		t.Fatalf("log = %v, want %v", api.log, want)
	}
}

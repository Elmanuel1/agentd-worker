package sandbox

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Elmanuel1/agentd-worker/internal/ids"
)

// fakeAgentd serves a session's resources, its files' content, uploads and deletes, and records
// each request. Like agentd, it answers a request without anthropic-version with a 400.
type fakeAgentd struct {
	mu        sync.Mutex
	resources string
	failFiles bool
	uploads   []string // "<file id> <filename> <content>"
	deletes   []string
	auth      []string
}

func (f *fakeAgentd) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = append(f.auth, r.Header.Get("Authorization")+" "+r.Header.Get("anthropic-beta"))
	if r.Header.Get("anthropic-version") == "" {
		http.Error(w, "anthropic-version: header is required", http.StatusBadRequest)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/sesn_1":
		fmt.Fprint(w, f.resources)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/content"):
		if f.failFiles {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, "content of %s", strings.Split(r.URL.Path, "/")[3])
	case r.Method == http.MethodPost && r.URL.Path == "/v1/files":
		file, header, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(file)
		id := fmt.Sprintf("file_%d", len(f.uploads)+1)
		f.uploads = append(f.uploads, id+" "+header.Filename+" "+string(body))
		fmt.Fprintf(w, `{"id":%q}`, id)
	case r.Method == http.MethodDelete:
		f.deletes = append(f.deletes, strings.TrimPrefix(r.URL.Path, "/v1/files/"))
	default:
		http.NotFound(w, r)
	}
}

func newAPI(t *testing.T, f *fakeAgentd) API {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return API{Item: WorkItem{Session: ids.SessionID("sesn_1"), BaseURL: srv.URL, Token: testToken(t)}, Client: srv.Client()}
}

// testToken is the work token writeItem's secret carries, "tok/+=".
func testToken(t *testing.T) ids.WorkToken {
	t.Helper()
	dir := t.TempDir()
	writeItem(t, dir, "")
	item, err := ReadWorkItem(dir)
	if err != nil {
		t.Fatal(err)
	}
	return item.Token
}

func TestStageFilesWhereLiveMountsThem(t *testing.T) {
	f := &fakeAgentd{resources: `{"resources":[{"type":"file","file_id":"file_a","mount_path":"/data.csv"},{"type":"file","file_id":"file_b"},{"type":"file","file_id":"file_c","mount_path":"/mnt/session/uploads/in/x.json"},{"type":"memory_store"}]}`}
	api := newAPI(t, f)
	uploads := t.TempDir()
	if _, err := api.StageFiles(context.Background(), uploads); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"data.csv": "content of file_a", "file_b": "content of file_b", "in/x.json": "content of file_c"} {
		got, err := os.ReadFile(filepath.Join(uploads, path))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", path, got, err)
		}
		if info, _ := os.Stat(filepath.Join(uploads, path)); info == nil || info.Mode().Perm() != 0o444 {
			t.Errorf("%s is not read-only", path)
		}
	}
	if !strings.HasPrefix(f.auth[0], "Bearer tok/+= ") {
		t.Errorf("auth = %q, want the work token", f.auth[0])
	}
}

func TestStageFilesFailsWhole(t *testing.T) {
	f := &fakeAgentd{resources: `{"resources":[{"type":"file","file_id":"file_a","mount_path":"/../../etc/x"}]}`}
	if _, err := newAPI(t, f).StageFiles(context.Background(), t.TempDir()); err == nil {
		t.Error("a mount path leaving the uploads directory was staged")
	}
	f = &fakeAgentd{resources: `{"resources":[{"type":"file","file_id":"file_a"}]}`, failFiles: true}
	if _, err := newAPI(t, f).StageFiles(context.Background(), t.TempDir()); err == nil {
		t.Error("a failed download did not fail staging")
	}
}

func TestSaveAndDeleteOutput(t *testing.T) {
	f := &fakeAgentd{}
	api := newAPI(t, f)
	id, err := api.SaveOutput(context.Background(), "report;v2.txt", []byte("hello"))
	if err != nil || id != "file_1" || f.uploads[0] != "file_1 report;v2.txt hello" {
		t.Fatalf("SaveOutput = %q, %v, uploads %v", id, err, f.uploads)
	}
	if err := api.DeleteOutput(context.Background(), id); err != nil || f.deletes[0] != "file_1" {
		t.Fatalf("DeleteOutput: %v, %v", err, f.deletes)
	}
}

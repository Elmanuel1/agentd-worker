package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveAndDeleteOutput(t *testing.T) {
	f := &fakeAgentd{}
	api := newAPI(t, f)
	id, err := api.SaveOutput(context.Background(), "u0/report;v2.txt", []byte("hello"))
	if err != nil || id != "file_1" || f.uploads[0] != "file_1 report;v2.txt hello u0/report;v2.txt" {
		t.Fatalf("SaveOutput = %q, %v, uploads %v", id, err, f.uploads)
	}
	if err := api.DeleteOutput(context.Background(), id); err != nil || f.deletes[0] != "file_1" {
		t.Fatalf("DeleteOutput: %v, %v", err, f.deletes)
	}
}

func TestOutputsReadsEveryPageAndNoClientUpload(t *testing.T) {
	f := &fakeAgentd{list: func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("after_id") == "" {
			fmt.Fprint(w, `{"data":[{"id":"file_2","filename":"r.json","path":"u1/r.json","scope":{"type":"session","id":"sesn_1"}},{"id":"file_x","filename":"in.txt"}],"has_more":true,"last_id":"file_x"}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"file_1","filename":"old.json","scope":{"type":"session","id":"sesn_1"}}],"has_more":false,"last_id":"file_1"}`)
	}}
	out, err := newAPI(t, f).Outputs(context.Background())
	if err != nil || len(out) != 2 || out[0].Path != "u1/r.json" || out[1].ID != "file_1" || out[1].Path != "" {
		t.Fatalf("Outputs = %+v, %v", out, err)
	}
}

func TestOutputsTellsAnAgentdWithoutTheListFromAFailure(t *testing.T) {
	for code, want := range map[int]bool{http.StatusUnauthorized: true, http.StatusInternalServerError: false} {
		f := &fakeAgentd{list: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }}
		_, err := newAPI(t, f).Outputs(context.Background())
		if err == nil || errors.Is(err, errNoOutputsList) != want {
			t.Errorf("%d: %v", code, err)
		}
	}
}

func TestFetchedOutputIsTheAgentsToChange(t *testing.T) {
	target := filepath.Join(t.TempDir(), "u0", "r.json")
	if err := newAPI(t, &fakeAgentd{}).FetchOutput(context.Background(), "file_1", target); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, %v", info, err)
	}
}

func TestACutDownloadLeavesNoFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		fmt.Fprint(w, "part")
	}))
	t.Cleanup(srv.Close)
	api := API{Item: WorkItem{BaseURL: srv.URL, Token: testToken(t)}, Client: srv.Client()}
	target := filepath.Join(t.TempDir(), "r.json")
	if err := api.FetchOutput(context.Background(), "file_1", target); err == nil {
		t.Error("a cut download did not fail")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("a cut download left a file: %v", err)
	}
}

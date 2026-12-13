package sandbox

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Elmanuel1/agentd-worker/internal/ids"
)

type zipEntry struct {
	name string
	mode os.FileMode
	body string
}

func bundle(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeSkills serves a session whose coordinator attaches skill_own and whose roster attaches
// skill_a (latest, also on a second member), skill_own again and skill_b at a fixed version.
type fakeSkills struct {
	mu      sync.Mutex
	bundles map[string][]byte // "<skill id>/<version>"
	paths   []string
	betas   []string
}

const rosterSession = `{"id":"sesn_1","agent":{"skills":[{"skill_id":"skill_own","version":"latest"}],
"multiagent":{"type":"coordinator","agents":[
 {"name":"one","skills":[{"skill_id":"skill_a","version":"latest"},{"skill_id":"skill_own","version":"latest"}]},
 {"name":"two","skills":[{"skill_id":"skill_a","version":"latest"},{"skill_id":"skill_b","version":"skver_b1"}]}]}}}`

func (f *fakeSkills) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.URL.Path)
	f.betas = append(f.betas, r.Header.Get("anthropic-beta"))
	if r.Header.Get("anthropic-version") == "" {
		http.Error(w, "anthropic-version: header is required", http.StatusBadRequest)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	switch {
	case r.URL.Path == "/v1/sessions/sesn_1":
		fmt.Fprint(w, rosterSession)
	case len(parts) == 3 && parts[1] == "skills":
		fmt.Fprintf(w, `{"id":%q,"latest_version":"skver_%s_latest"}`, parts[2], strings.TrimPrefix(parts[2], "skill_"))
	case len(parts) == 6 && parts[5] == "content":
		b, ok := f.bundles[parts[2]+"/"+parts[4]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	default:
		http.NotFound(w, r)
	}
}

func skillsAPI(t *testing.T, f *fakeSkills) API {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return API{Item: WorkItem{Session: ids.SessionID("sesn_1"), BaseURL: srv.URL, Token: testToken(t)}, Client: srv.Client()}
}

func TestRosterSkillsLeavesOutTheAgentsOwnAndRepeats(t *testing.T) {
	refs, err := skillsAPI(t, &fakeSkills{}).RosterSkills(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []SkillRef{{"skill_a", "latest"}, {"skill_b", "skver_b1"}}
	if fmt.Sprint(refs) != fmt.Sprint(want) {
		t.Fatalf("roster skills = %v, want %v", refs, want)
	}
}

func TestStageSkillsUnpacksEachSubAgentSkill(t *testing.T) {
	f := &fakeSkills{bundles: map[string][]byte{
		"skill_a/skver_a_latest": bundle(t,
			zipEntry{"grouping/SKILL.md", 0o644, "a"},
			zipEntry{"grouping/scripts/run.py", 0o755, "print(1)"}),
		"skill_b/skver_b1": bundle(t, zipEntry{"citing/SKILL.md", 0, "b"}),
	}}
	dir := t.TempDir()
	if err := skillsAPI(t, f).StageSkills(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{"grouping/SKILL.md": "a", "grouping/scripts/run.py": "print(1)", "citing/SKILL.md": "b"} {
		got, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil || string(got) != body {
			t.Fatalf("%s = %q, %v; want %q", path, got, err, body)
		}
	}
	info, err := os.Stat(filepath.Join(dir, "grouping/scripts/run.py"))
	if err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("run.py lost its executable bit: %v %v", info.Mode(), err)
	}
	for _, p := range f.paths {
		if strings.Contains(p, "skill_own") {
			t.Fatalf("downloaded the agent's own skill, which ant downloads: %s", p)
		}
	}
	for i, p := range f.paths {
		if strings.HasPrefix(p, "/v1/skills/") && f.betas[i] != betaSkills {
			t.Fatalf("%s sent anthropic-beta %q, want %q", p, f.betas[i], betaSkills)
		}
	}
}

func TestStageSkillsRefusesAPathOutsideTheBundle(t *testing.T) {
	for _, name := range []string{"../escape/SKILL.md", "SKILL.md"} {
		f := &fakeSkills{bundles: map[string][]byte{
			"skill_a/skver_a_latest": bundle(t, zipEntry{name, 0o644, "x"}),
			"skill_b/skver_b1":       bundle(t, zipEntry{"citing/SKILL.md", 0o644, "b"}),
		}}
		dir := t.TempDir()
		if err := skillsAPI(t, f).StageSkills(context.Background(), dir); err == nil {
			t.Fatalf("%s: staged a file outside a bundle directory", name)
		}
	}
}

func TestStageSkillsFailsWhenABundleIsMissing(t *testing.T) {
	f := &fakeSkills{bundles: map[string][]byte{}}
	if err := skillsAPI(t, f).StageSkills(context.Background(), t.TempDir()); err == nil {
		t.Fatal("staged without the sub-agents' skills")
	}
}

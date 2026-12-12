package sandbox

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeItem writes a work item as the fetch container leaves it: URL-safe base64 JSON without
// padding.
func writeItem(t *testing.T, dir, env string) {
	t.Helper()
	payload := `{"sessions_token":"tok/+=","environment_variables":{` + env + `}}`
	secret := strings.TrimRight(base64.URLEncoding.EncodeToString([]byte(payload)), "=")
	for name, v := range map[string]string{"session_id": "sesn_1", "base_url": "https://agentd.example:8443/", "secret": secret} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadWorkItemKeepsTheVariablesASessionMaySet(t *testing.T) {
	dir := t.TempDir()
	writeItem(t, dir, `"GITHUB_TOKEN":"agentd-ph-1","QUOTED":"a b'c","ANTHROPIC_BASE_URL":"evil","1BAD":"x","BAD\n":"y"`)
	item, err := ReadWorkItem(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"GITHUB_TOKEN": "agentd-ph-1", "QUOTED": "a b'c"}
	if len(item.Env) != len(want) || item.Env["GITHUB_TOKEN"] != want["GITHUB_TOKEN"] || item.Env["QUOTED"] != want["QUOTED"] {
		t.Fatalf("env = %v, want %v", item.Env, want)
	}
	if item.Token.Reveal() != "tok/+=" || item.Session != "sesn_1" || item.BaseURL != "https://agentd.example:8443" {
		t.Fatalf("item = %+v", item)
	}
	if h := item.Host(); h != "agentd.example" {
		t.Fatalf("Host() = %q", h)
	}
}

func TestReadWorkItemTakesAPaddedSecret(t *testing.T) {
	dir := t.TempDir()
	writeItem(t, dir, `"A":"1"`)
	raw, _ := os.ReadFile(filepath.Join(dir, "secret"))
	padded := string(raw) + strings.Repeat("=", (4-len(raw)%4)%4)
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte(padded+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if item, err := ReadWorkItem(dir); err != nil || item.Env["A"] != "1" {
		t.Fatalf("padded secret: %v %v", item.Env, err)
	}
}

func TestReadWorkItemRefusesASecretWithoutAToken(t *testing.T) {
	dir := t.TempDir()
	writeItem(t, dir, "")
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte(base64.RawURLEncoding.EncodeToString([]byte(`{}`))), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadWorkItem(dir); err == nil {
		t.Fatal("a secret with no sessions token was accepted")
	}
}

func TestWaitWorkItemWaitsForTheSecret(t *testing.T) {
	dir := t.TempDir()
	go func() {
		time.Sleep(50 * time.Millisecond)
		writeItem(t, dir, `"A":"1"`)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if item, err := WaitWorkItem(ctx, dir, 10*time.Millisecond); err != nil || item.Env["A"] != "1" {
		t.Fatalf("WaitWorkItem = %v, %v", item.Env, err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := WaitWorkItem(ctx, t.TempDir(), 10*time.Millisecond); err == nil {
		t.Fatal("WaitWorkItem returned without a secret")
	}
}

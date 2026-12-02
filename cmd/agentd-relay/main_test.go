package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestReadWorkItem(t *testing.T) {
	for name, enc := range map[string]*base64.Encoding{"padded": base64.URLEncoding, "unpadded": base64.RawURLEncoding} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			secret := enc.EncodeToString([]byte(`{"sessions_token":"work/+=?","environment_variables":{}}`))
			_ = os.WriteFile(filepath.Join(dir, "secret"), []byte(secret+"\n"), 0o600)
			_ = os.WriteFile(filepath.Join(dir, "session_id"), []byte("sesn_1\n"), 0o600)
			session, token, err := readWorkItem(dir)
			if err != nil || session != "sesn_1" || token.Reveal() != "work/+=?" {
				t.Fatalf("readWorkItem: %q, %v; want sesn_1 and the sessions token", session, err)
			}
		})
	}
}

func TestReadWorkItemRefuses(t *testing.T) {
	cases := map[string]struct{ session, secret string }{
		"no session id":       {"", base64.RawURLEncoding.EncodeToString([]byte(`{"sessions_token":"t"}`))},
		"unsafe session id":   {"sesn_1/../x", base64.RawURLEncoding.EncodeToString([]byte(`{"sessions_token":"t"}`))},
		"no sessions token":   {"sesn_1", base64.RawURLEncoding.EncodeToString([]byte(`{}`))},
		"secret not base64":   {"sesn_1", "%%%"},
		"work item not there": {},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if c.secret != "" {
				_ = os.WriteFile(filepath.Join(dir, "secret"), []byte(c.secret), 0o600)
				_ = os.WriteFile(filepath.Join(dir, "session_id"), []byte(c.session), 0o600)
			}
			if _, _, err := readWorkItem(dir); err == nil {
				t.Error("readWorkItem: no error")
			}
		})
	}
}

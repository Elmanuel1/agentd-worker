package relay

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
)

// tokenServer stands in for the controller's POST /v1/session-tokens: tok-1, tok-2, ... per call.
type tokenServer struct {
	calls    atomic.Int32
	attempts atomic.Int32
	fail     atomic.Bool
	reply    *tokenReply
	during   func()
}

// tokenReply is a fixed answer the token server gives instead of a token.
type tokenReply struct {
	status int
	body   string
}

func (s *tokenServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.attempts.Add(1)
	if s.during != nil {
		s.during()
	}
	if user, pass, ok := r.BasicAuth(); r.Method != http.MethodPost || !ok || user != "sesn_1" || pass != "work/+=" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if s.fail.Load() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if s.reply != nil {
		w.WriteHeader(s.reply.status)
		_, _ = w.Write([]byte(s.reply.body))
		return
	}
	n := s.calls.Add(1)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": fmt.Sprintf("tok-%d", n), "issued_token_type": "urn:ietf:params:oauth:token-type:jwt",
		"token_type": "Bearer", "expires_in": 3600,
	})
}

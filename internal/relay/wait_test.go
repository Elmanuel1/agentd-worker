package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// scripted answers each CONNECT with the next status of its script, then the last one.
type scripted struct {
	statuses []int
	reason   string
	n        atomic.Int32
}

func (s *scripted) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i := min(int(s.n.Add(1))-1, len(s.statuses)-1)
	if s.reason != "" {
		w.Header().Set("X-Iron-Proxy-Error", s.reason)
	}
	w.WriteHeader(s.statuses[i])
}

// EPC-24: the wait ends once the pair proxy answers the CONNECT, after the relay's own refusals.
func TestWaitEndsWhenTheProxyAnswers(t *testing.T) {
	cases := map[string]*scripted{
		"tunnel opened":              {statuses: []int{http.StatusBadGateway, http.StatusProxyAuthRequired, http.StatusOK}},
		"host outside the allowlist": {statuses: []int{http.StatusForbidden}},
	}
	for name, s := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(s)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := Wait(ctx, srv.Listener.Addr().String(), "api.example.test:443", time.Millisecond); err != nil {
				t.Fatalf("Wait: %v", err)
			}
		})
	}
}

// EPC-24: a refusal of the token or the tenant never ends the wait; it fails closed at its end.
func TestWaitFailsClosed(t *testing.T) {
	cases := map[string]*scripted{
		"no token":       {statuses: []int{http.StatusProxyAuthRequired}},
		"tenant refused": {statuses: []int{http.StatusForbidden}, reason: "tenant_refused"},
		"proxy down":     {statuses: []int{http.StatusBadGateway}},
	}
	for name, s := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(s)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			err := Wait(ctx, srv.Listener.Addr().String(), "api.example.test:443", time.Millisecond)
			if err == nil || !strings.Contains(err.Error(), "no CONNECT") {
				t.Fatalf("Wait: %v; want a failure", err)
			}
		})
	}
}

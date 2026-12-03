package relay

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRefusesWhatIsNotAProxyRequest(t *testing.T) {
	r := newRig(t, true)
	if status, _, _ := r.connectTo(t, "api.example.test"); status != http.StatusBadRequest {
		t.Errorf("CONNECT without a port: status %d; want 400", status)
	}
	resp, err := http.Get("http://" + r.relay + "/path")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("origin-form GET: status %d; want 400", resp.StatusCode)
	}
	if got := r.proxy.seen(); len(got) != 0 {
		t.Errorf("the proxy saw %q; want nothing", got)
	}
}

func TestPairProxyDownAnswers502(t *testing.T) {
	r := newRig(t, true)
	r.up.Close()
	if status, _, _ := r.connect(t); status != http.StatusBadGateway {
		t.Errorf("CONNECT: status %d; want 502", status)
	}
	if status, _ := r.get(t); status != http.StatusBadGateway {
		t.Errorf("GET: status %d; want 502", status)
	}
}

// A refused request whose body cannot be sent again gets the proxy's answer; the renewed token
// serves the next request.
func TestRefusedBodyIsNotReplayed(t *testing.T) {
	r := newRig(t, true)
	r.proxy.refuse["Bearer tok-1"] = http.StatusProxyAuthRequired
	req, _ := http.NewRequest(http.MethodPost, "http://plain.example.test/upload", strings.NewReader("payload"))
	if status, _ := r.send(t, req); status != http.StatusProxyAuthRequired {
		t.Errorf("POST: status %d; want the proxy's 407", status)
	}
	if status, _ := r.get(t); status != http.StatusOK {
		t.Errorf("GET after the renewal: status %d; want 200", status)
	}
	if got, want := r.proxy.seen(), []string{"Bearer tok-1", "Bearer tok-2"}; !slices.Equal(got, want) {
		t.Errorf("the proxy saw %q; want %q", got, want)
	}
}

// After a failed renewal the relay keeps the old token without asking again for retryAfter.
func TestFailedRenewalWaitsBeforeRetrying(t *testing.T) {
	r := newRig(t, true)
	r.connect(t)
	r.tokens.fail.Store(true)
	r.clock.add(31 * time.Minute)
	r.connect(t)
	r.clock.add(10 * time.Second)
	r.connect(t)
	if n := r.tokens.attempts.Load(); n != 2 {
		t.Errorf("token requests within retryAfter of a failure: %d; want 2", n)
	}
	r.clock.add(retryAfter)
	r.connect(t)
	if n := r.tokens.attempts.Load(); n != 3 {
		t.Errorf("token requests after retryAfter: %d; want 3", n)
	}
	if got := r.proxy.seen(); !slices.Equal(got, slices.Repeat([]string{"Bearer tok-1"}, 4)) {
		t.Errorf("the proxy saw %q; want tok-1 four times", got)
	}
}

func TestWaitFailsWhenNothingListens(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	if _, err := probe(t.Context(), addr, "api.example.test:443"); err == nil {
		t.Error("probe of a closed port: no error")
	}
}

// A renewal that fails just before expiry never stretches the token past it.
func TestFailedRenewalNearExpiryAnswers407AtExpiry(t *testing.T) {
	r := newRig(t, true)
	r.connect(t)
	r.tokens.fail.Store(true)
	r.clock.add(59*time.Minute + 50*time.Second)
	if status, _, _ := r.connect(t); status != http.StatusOK {
		t.Errorf("CONNECT 10 s before expiry: status %d; want 200 on the old token", status)
	}
	r.clock.add(15 * time.Second)
	if status, _, _ := r.connect(t); status != http.StatusProxyAuthRequired {
		t.Errorf("CONNECT past expiry: status %d; want the relay's 407", status)
	}
	if got := r.proxy.seen(); len(got) != 2 {
		t.Errorf("the proxy saw %q; want two requests, none past expiry", got)
	}
}

// A tool that hangs up during a renewal does not cancel it.
func TestFetchOutlivesTheClientRequest(t *testing.T) {
	ts := httptest.NewServer(&tokenServer{})
	defer ts.Close()
	tokens := &Tokens{URL: ts.URL, Session: "sesn_1", WorkToken: workToken(t), Client: ts.Client(), Now: time.Now, Log: discard}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if token, err := tokens.Get(ctx); err != nil || token != "tok-1" {
		t.Errorf("Get with a cancelled request: %q, %v; want tok-1", token, err)
	}
}

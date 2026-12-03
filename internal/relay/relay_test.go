package relay

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

// W6: a CONNECT reaches the pair proxy with the session token as Bearer and without the client's
// own Proxy-Authorization, and the tunnel then only copies bytes.
func TestConnectSendsBearerAndDropsClientHeader(t *testing.T) {
	r := newRig(t, true)
	status, _, echoed := r.connect(t)
	if status != http.StatusOK || echoed != "ping" {
		t.Fatalf("CONNECT: status %d, echoed %q; want 200 and ping", status, echoed)
	}
	if got := r.proxy.seen(); !slices.Equal(got, []string{"Bearer tok-1"}) {
		t.Errorf("the proxy saw Proxy-Authorization %q; want only Bearer tok-1", got)
	}
}

// W6: an absolute-form http request reaches the pair proxy in absolute form with the Bearer token.
func TestAbsoluteFormSendsBearerAndDropsClientHeader(t *testing.T) {
	r := newRig(t, true)
	status, body := r.get(t)
	if status != http.StatusOK || body != "GET http://plain.example.test/path?q=1" {
		t.Fatalf("GET: status %d, body %q; want 200 and the absolute URL", status, body)
	}
	if got := r.proxy.seen(); !slices.Equal(got, []string{"Bearer tok-1"}) {
		t.Errorf("the proxy saw Proxy-Authorization %q; want only Bearer tok-1", got)
	}
}

// Until the controller issues tokens, the relay forwards with no Proxy-Authorization at all.
func TestNoTokenURLSendsNoHeader(t *testing.T) {
	r := newRig(t, false)
	if status, _, echoed := r.connect(t); status != http.StatusOK || echoed != "ping" {
		t.Fatalf("CONNECT: status %d, echoed %q; want 200 and ping", status, echoed)
	}
	if status, _ := r.get(t); status != http.StatusOK {
		t.Fatalf("GET: status %d; want 200", status)
	}
	if got := r.proxy.seen(); !slices.Equal(got, []string{"", ""}) {
		t.Errorf("the proxy saw Proxy-Authorization %q; want none", got)
	}
}

// W6: the token is renewed once half its life has passed, not before.
func TestRenewsAtHalfLife(t *testing.T) {
	r := newRig(t, true)
	r.connect(t)
	r.clock.add(29 * time.Minute)
	r.connect(t)
	r.clock.add(time.Minute)
	r.connect(t)
	want := []string{"Bearer tok-1", "Bearer tok-1", "Bearer tok-2"}
	if got := r.proxy.seen(); !slices.Equal(got, want) {
		t.Errorf("the proxy saw %q; want %q", got, want)
	}
}

// W6: a 401 or 407 from the pair proxy renews the token and sends the request once more.
func TestRenewsOnRefusal(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusProxyAuthRequired} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			r := newRig(t, true)
			r.proxy.refuse["Bearer tok-1"] = status
			if got, _, echoed := r.connect(t); got != http.StatusOK || echoed != "ping" {
				t.Errorf("CONNECT: status %d, echoed %q; want 200 and ping after renewal", got, echoed)
			}
			r.proxy.refuse["Bearer tok-2"] = status
			if got, _ := r.get(t); got != http.StatusOK {
				t.Errorf("GET: status %d; want 200 after renewal", got)
			}
			want := []string{"Bearer tok-1", "Bearer tok-2", "Bearer tok-2", "Bearer tok-3"}
			if got := r.proxy.seen(); !slices.Equal(got, want) {
				t.Errorf("the proxy saw %q; want %q", got, want)
			}
		})
	}
}

// A refusal that persists after one renewal reaches the client with the proxy's reason.
func TestRenewsOnlyOnce(t *testing.T) {
	r := newRig(t, true)
	r.proxy.refuse["Bearer tok-1"] = http.StatusProxyAuthRequired
	r.proxy.refuse["Bearer tok-2"] = http.StatusProxyAuthRequired
	status, reason, _ := r.connect(t)
	if status != http.StatusProxyAuthRequired || reason != "tenant_token_invalid" {
		t.Errorf("CONNECT: status %d, reason %q; want the proxy's 407 tenant_token_invalid", status, reason)
	}
	if n := r.tokens.calls.Load(); n != 2 {
		t.Errorf("token fetches: %d; want 2", n)
	}
}

// W6: with a token URL and no valid token the relay answers 407 and sends nothing upstream.
func TestNoTokenAnswers407(t *testing.T) {
	r := newRig(t, true)
	r.tokens.fail.Store(true)
	if status, _, _ := r.connect(t); status != http.StatusProxyAuthRequired {
		t.Errorf("CONNECT: status %d; want 407", status)
	}
	if status, _ := r.get(t); status != http.StatusProxyAuthRequired {
		t.Errorf("GET: status %d; want 407", status)
	}
	if got := r.proxy.seen(); len(got) != 0 {
		t.Errorf("the proxy saw %q; want nothing", got)
	}
}

// A failed renewal keeps the old token until it expires, then the relay fails closed.
func TestFailedRenewalKeepsTokenUntilExpiry(t *testing.T) {
	r := newRig(t, true)
	r.connect(t)
	r.tokens.fail.Store(true)
	r.clock.add(45 * time.Minute)
	if status, _, _ := r.connect(t); status != http.StatusOK {
		t.Errorf("CONNECT at 45 min: status %d; want 200 on the old token", status)
	}
	r.clock.add(15 * time.Minute)
	if status, _, _ := r.connect(t); status != http.StatusProxyAuthRequired {
		t.Errorf("CONNECT at 60 min: status %d; want 407", status)
	}
}

// A refused renewal after a 401 leaves the relay with no token: 407, not the refused token again.
func TestFailedRenewalAfterRefusalAnswers407(t *testing.T) {
	r := newRig(t, true)
	r.proxy.refuse["Bearer tok-1"] = http.StatusUnauthorized
	r.connect(t)
	r.tokens.fail.Store(true)
	r.proxy.refuse["Bearer tok-2"] = http.StatusUnauthorized
	status, reason, _ := r.connect(t)
	if status != http.StatusProxyAuthRequired || reason != "" {
		t.Errorf("CONNECT: status %d, reason %q; want the relay's own 407", status, reason)
	}
}

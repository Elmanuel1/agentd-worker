package relay

import (
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// A token past its expiry is never sent: the relay fetches a new one before the request.
func TestExpiredTokenIsRenewedBeforeUse(t *testing.T) {
	r := newRig(t, true)
	r.connect(t)
	r.clock.add(61 * time.Minute)
	if status, _, _ := r.connect(t); status != http.StatusOK {
		t.Errorf("CONNECT after expiry: status %d; want 200 on a new token", status)
	}
	if got, want := r.proxy.seen(), []string{"Bearer tok-1", "Bearer tok-2"}; !slices.Equal(got, want) {
		t.Errorf("the proxy saw %q; want %q", got, want)
	}
}

// Any answer from the token endpoint that is not a usable Bearer token leaves the relay with no
// token: it answers 407 and sends nothing upstream.
func TestUnusableTokenAnswersGive407(t *testing.T) {
	cases := map[string]tokenReply{
		"401":                   {status: http.StatusUnauthorized},
		"403":                   {status: http.StatusForbidden},
		"503":                   {status: http.StatusServiceUnavailable},
		"not JSON":              {status: http.StatusOK, body: "<html>"},
		"no access_token":       {status: http.StatusOK, body: `{"token_type":"Bearer","expires_in":3600}`},
		"no expires_in":         {status: http.StatusOK, body: `{"access_token":"tok","token_type":"Bearer"}`},
		"expires_in zero":       {status: http.StatusOK, body: `{"access_token":"tok","token_type":"Bearer","expires_in":0}`},
		"token_type not Bearer": {status: http.StatusOK, body: `{"access_token":"tok","token_type":"N_A","expires_in":3600}`},
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, true)
			r.tokens.reply = &reply
			if status, _, _ := r.connect(t); status != http.StatusProxyAuthRequired {
				t.Errorf("CONNECT: status %d; want the relay's 407", status)
			}
			if got := r.proxy.seen(); len(got) != 0 {
				t.Errorf("the proxy saw %q; want nothing", got)
			}
		})
	}
}

// With no token, each request asks the endpoint again, so the relay recovers as soon as the
// endpoint does.
func TestFailingTokenEndpointRecovers(t *testing.T) {
	r := newRig(t, true)
	r.tokens.fail.Store(true)
	for range 2 {
		if status, _, _ := r.connect(t); status != http.StatusProxyAuthRequired {
			t.Errorf("CONNECT while the endpoint fails: status %d; want 407", status)
		}
	}
	r.tokens.fail.Store(false)
	if status, _, _ := r.connect(t); status != http.StatusOK {
		t.Errorf("CONNECT after the endpoint recovered: status %d; want 200", status)
	}
	if n := r.tokens.attempts.Load(); n != 3 {
		t.Errorf("token requests: %d; want one per CONNECT", n)
	}
}

// A token the proxy cannot parse (a malformed JWT, or one with no exp) is refused with 407; the
// relay renews once, and when the new token is refused too the tool gets the proxy's answer.
func TestMalformedTokenIsRenewedOnce(t *testing.T) {
	r := newRig(t, true)
	r.proxy.refuse["Bearer tok-1"] = http.StatusProxyAuthRequired
	r.proxy.refuse["Bearer tok-2"] = http.StatusProxyAuthRequired
	if status, _ := r.get(t); status != http.StatusProxyAuthRequired {
		t.Errorf("GET: status %d; want the proxy's 407", status)
	}
	if got, want := r.proxy.seen(), []string{"Bearer tok-1", "Bearer tok-2"}; !slices.Equal(got, want) {
		t.Errorf("the proxy saw %q; want %q", got, want)
	}
}

// A token endpoint that refuses connections leaves the relay with no token: 407, nothing upstream.
func TestUnreachableTokenEndpointAnswers407(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + ln.Addr().String()
	_ = ln.Close()
	r := newRig(t, false)
	tokens := &Tokens{URL: closed, Session: "sesn_1", WorkToken: workToken(t), Client: &http.Client{}, Now: r.clock.Now, Log: discard}
	rs := httptest.NewServer(New(r.up.Listener.Addr().String(), tokens, discard))
	t.Cleanup(rs.Close)
	r.relay = rs.Listener.Addr().String()
	if status, _, _ := r.connect(t); status != http.StatusProxyAuthRequired {
		t.Errorf("CONNECT: status %d; want the relay's 407", status)
	}
	if status, _ := r.get(t); status != http.StatusProxyAuthRequired {
		t.Errorf("GET: status %d; want the relay's 407", status)
	}
	if got := r.proxy.seen(); len(got) != 0 {
		t.Errorf("the proxy saw %q; want nothing", got)
	}
}

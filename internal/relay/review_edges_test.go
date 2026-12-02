package relay

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

// An origin's 401 is not a refusal of the session token: it reaches the tool with its challenge,
// and the relay asks for no new token.
func TestOrigin401PassesThrough(t *testing.T) {
	r := newRig(t, true)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: r.relay})}}
	resp, err := client.Get("http://plain.example.test/origin-401")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != `Basic realm="origin"` {
		t.Errorf("GET: status %d, challenge %q; want the origin's 401 and its challenge", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	if n := r.tokens.calls.Load(); n != 1 {
		t.Errorf("token fetches: %d; want 1", n)
	}
}

// A renewal that fails after the token expired, though it started before, gives no token.
func TestRenewalFailingPastExpiryAnswers407(t *testing.T) {
	r := newRig(t, true)
	r.connect(t)
	r.tokens.fail.Store(true)
	r.tokens.during = func() { r.clock.add(10 * time.Second) }
	r.clock.add(59*time.Minute + 55*time.Second)
	if status, _, _ := r.connect(t); status != http.StatusProxyAuthRequired {
		t.Errorf("CONNECT whose renewal failed past expiry: status %d; want the relay's 407", status)
	}
}

// A proxy that refuses a CONNECT and then withholds the body cannot hold the relay past the
// handshake timeout.
func TestStalledRefusalEnds(t *testing.T) {
	handshakeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { handshakeTimeout = 30 * time.Second })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Read(make([]byte, 4096))
		_, _ = io.WriteString(conn, "HTTP/1.1 403 Forbidden\r\nContent-Length: 10\r\n\r\n")
		time.Sleep(5 * time.Second)
	}()
	h := New(ln.Addr().String(), nil, discard)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.connect(&discardWriter{header: http.Header{}}, &http.Request{Method: http.MethodConnect, Host: "api.example.test:443"})
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("the relay still waits on a refusal whose body never came")
	}
}

type discardWriter struct{ header http.Header }

func (d *discardWriter) Header() http.Header         { return d.header }
func (d *discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (d *discardWriter) WriteHeader(int)             {}

// Cancelling the wait ends a probe whose CONNECT never gets an answer.
func TestProbeEndsWhenCancelled(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	if _, err := probe(ctx, ln.Addr().String(), "api.example.test:443"); err == nil {
		t.Error("probe after cancel: no error")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("probe took %s after cancel; want it to end at once", d)
	}
}

// A tool that gives up while the pair proxy has not answered its CONNECT frees the relay at once.
func TestCancelledHandshakeEnds(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()
	h := New(ln.Addr().String(), nil, discard)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	req := (&http.Request{Method: http.MethodConnect, Host: "api.example.test:443"}).WithContext(ctx)
	start := time.Now()
	h.connect(&discardWriter{header: http.Header{}}, req)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("connect took %s after the request was cancelled; want it to end at once", d)
	}
}

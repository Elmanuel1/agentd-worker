package relay

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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
	h := New(stalledProxy(t, stalledRefusal), nil, discard)
	if d := connectFor(t.Context(), h); d > 3*time.Second {
		t.Errorf("connect took %s on a refusal whose body never came; want the handshake timeout", d)
	}
}

const stalledRefusal = "HTTP/1.1 403 Forbidden\r\nContent-Length: 10\r\n\r\n"

// stalledProxy answers one CONNECT with head, possibly nothing, and then sends no more.
func stalledProxy(t *testing.T, head string) string {
	t.Helper()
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
		t.Cleanup(func() { _ = conn.Close() })
		_, _ = conn.Read(make([]byte, 4096))
		_, _ = io.WriteString(conn, head)
	}()
	return ln.Addr().String()
}

// connectFor runs one CONNECT through h on ctx and returns how long it took.
func connectFor(ctx context.Context, h *Handler) time.Duration {
	start := time.Now()
	h.connect(&discardWriter{header: http.Header{}}, (&http.Request{Method: http.MethodConnect, Host: "api.example.test:443"}).WithContext(ctx))
	return time.Since(start)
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

// A tool that gives up before the pair proxy has answered its CONNECT, or while the relay copies
// a refusal whose body never comes, frees the relay at once, and the relay logs no proxy failure.
func TestCancelledRequestEnds(t *testing.T) {
	for name, head := range map[string]string{"handshake": "", "refusal body": stalledRefusal} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			h := New(stalledProxy(t, head), nil, slog.New(slog.NewTextHandler(&logs, nil)))
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(100*time.Millisecond, cancel)
			if d := connectFor(ctx, h); d > 2*time.Second {
				t.Errorf("connect took %s after the request was cancelled; want it to end at once", d)
			}
			if strings.Contains(logs.String(), "level=WARN") {
				t.Errorf("a cancelled request logged %q; want no WARN", logs.String())
			}
		})
	}
}

// A pair proxy that takes an absolute-form request and never sends headers gets the relay's 502
// once the header wait ends.
func TestStalledResponseHeadersAnswer502(t *testing.T) {
	responseHeaderTimeout = 200 * time.Millisecond
	t.Cleanup(func() { responseHeaderTimeout = 2 * time.Minute })
	rs := httptest.NewServer(New(stalledProxy(t, ""), nil, discard))
	t.Cleanup(rs.Close)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: rs.Listener.Addr().String()})}}
	resp, err := client.Get("http://plain.example.test/slow")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("GET: status %d; want the relay's 502", resp.StatusCode)
	}
}

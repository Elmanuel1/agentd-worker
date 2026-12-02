package relay

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Elmanuel1/agentd-worker/internal/ids"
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

// pairProxy stands in for iron-proxy: it records each request's Proxy-Authorization, refuses the
// tokens in refuse, echoes bytes through a CONNECT tunnel and answers absolute-form requests with
// the URL it got.
type pairProxy struct {
	mu     sync.Mutex
	auths  []string
	urls   []string
	refuse map[string]int
}

func (p *pairProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Proxy-Authorization")
	p.mu.Lock()
	p.auths = append(p.auths, auth)
	p.urls = append(p.urls, r.RequestURI)
	status := p.refuse[auth]
	p.mu.Unlock()
	if status != 0 {
		w.Header().Set("X-Iron-Proxy-Error", "tenant_token_invalid")
		if status == http.StatusUnauthorized {
			w.Header().Set("X-Iron-Proxy-Error", "tenant_token_expired")
		}
		w.WriteHeader(status)
		return
	}
	if r.RequestURI == "http://plain.example.test/origin-401" {
		w.Header().Set("WWW-Authenticate", `Basic realm="origin"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodConnect {
		_, _ = fmt.Fprintf(w, "%s %s", r.Method, r.RequestURI)
		return
	}
	conn, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
	_, _ = io.Copy(conn, buf)
}

func (p *pairProxy) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.auths...)
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

var discard = slog.New(slog.DiscardHandler)

func workToken(t *testing.T) ids.WorkToken {
	t.Helper()
	secret := base64.RawURLEncoding.EncodeToString([]byte(`{"sessions_token":"work/+="}`))
	token, err := ids.NewSecret(secret).WorkToken()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

type rig struct {
	proxy  *pairProxy
	tokens *tokenServer
	clock  *clock
	relay  string
	up     *httptest.Server
}

// newRig starts a pair proxy, a token server and a relay between them; withTokens false runs
// the relay as before the controller issues tokens.
func newRig(t *testing.T, withTokens bool) *rig {
	t.Helper()
	r := &rig{proxy: &pairProxy{refuse: map[string]int{}}, tokens: &tokenServer{}, clock: &clock{t: time.Unix(1_800_000_000, 0)}}
	up := httptest.NewServer(r.proxy)
	t.Cleanup(up.Close)
	r.up = up
	ts := httptest.NewServer(r.tokens)
	t.Cleanup(ts.Close)
	var tokens *Tokens
	if withTokens {
		tokens = &Tokens{URL: ts.URL, Session: "sesn_1", WorkToken: workToken(t), Client: ts.Client(), Now: r.clock.Now, Log: discard}
	}
	upURL, _ := url.Parse(up.URL)
	rs := httptest.NewServer(New(upURL.Host, tokens, discard))
	t.Cleanup(rs.Close)
	r.relay = rs.Listener.Addr().String()
	return r
}

// connect opens a tunnel through the relay with the client's own Proxy-Authorization, sends
// ping, and returns the CONNECT status, the refusal header and what came back.
func (r *rig) connect(t *testing.T) (int, string, string) {
	t.Helper()
	return r.connectTo(t, "api.example.test:443")
}

func (r *rig) connectTo(t *testing.T, target string) (int, string, string) {
	t.Helper()
	conn, err := net.Dial("tcp", r.relay)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic c2Vzbl8xOndvcms=\r\n\r\n", target, target)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, resp.Header.Get("X-Iron-Proxy-Error"), ""
	}
	_, _ = io.WriteString(conn, "ping")
	_ = conn.(*net.TCPConn).CloseWrite()
	echoed, _ := io.ReadAll(br)
	return resp.StatusCode, "", string(echoed)
}

// get sends an absolute-form GET through the relay with the client's own Proxy-Authorization.
func (r *rig) get(t *testing.T) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://plain.example.test/path?q=1", nil)
	return r.send(t, req)
}

// send sends req through the relay as a proxy, with the client's own Proxy-Authorization.
func (r *rig) send(t *testing.T, req *http.Request) (int, string) {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: r.relay, User: url.UserPassword("sesn_1", "work")})}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

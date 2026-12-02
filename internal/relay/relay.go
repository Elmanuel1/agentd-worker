package relay

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

// handshakeTimeout bounds the dial and the CONNECT exchange with the pair proxy.
const handshakeTimeout = 30 * time.Second

// Relay forwards CONNECT and absolute-form http requests to the pair proxy. With no Tokens it
// forwards without a Bearer header, as before the controller issues tokens.
type Relay struct {
	upstream string
	tokens   *Tokens
	log      *slog.Logger
	dialer   net.Dialer
	http     *httputil.ReverseProxy
}

// New returns a relay to the pair proxy at upstream (host:port).
func New(upstream string, tokens *Tokens, log *slog.Logger) *Relay {
	r := &Relay{upstream: upstream, tokens: tokens, log: log, dialer: net.Dialer{Timeout: handshakeTimeout}}
	base := &http.Transport{
		Proxy:               http.ProxyURL(&url.URL{Scheme: "http", Host: upstream}),
		DialContext:         r.dialer.DialContext,
		DisableCompression:  true,
		TLSHandshakeTimeout: handshakeTimeout,
	}
	r.http = &httputil.ReverseProxy{
		// The client's Proxy-Authorization is a hop-by-hop header the reverse proxy drops; the
		// transport adds the Bearer one.
		Rewrite:       func(*httputil.ProxyRequest) {},
		Transport:     &bearerTransport{base: base, tokens: tokens},
		FlushInterval: -1,
		ErrorHandler:  r.fail,
	}
	return r
}

func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	switch {
	case req.Method == http.MethodConnect:
		r.connect(w, req)
	case req.URL.IsAbs() && req.URL.Scheme == "http":
		r.http.ServeHTTP(w, req)
	default:
		http.Error(w, "the relay forwards CONNECT and absolute-form http requests only", http.StatusBadRequest)
	}
}

func (r *Relay) connect(w http.ResponseWriter, req *http.Request) {
	if _, _, err := net.SplitHostPort(req.Host); err != nil {
		http.Error(w, "CONNECT needs host:port", http.StatusBadRequest)
		return
	}
	ctx := req.Context()
	token, err := r.token(ctx)
	if err != nil {
		r.fail(w, req, err)
		return
	}
	up, upBuf, resp, err := r.dialConnect(ctx, req.Host, token)
	if err == nil && r.tokens != nil && refusesToken(resp.StatusCode) {
		_ = up.Close()
		if token, err = r.tokens.Renew(ctx, token); err == nil {
			up, upBuf, resp, err = r.dialConnect(ctx, req.Host, token)
		}
	}
	if err != nil {
		r.fail(w, req, err)
		return
	}
	defer up.Close()
	if resp.StatusCode != http.StatusOK {
		writeResponse(w, resp)
		return
	}
	client, clientBuf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		r.log.Warn("taking over the client connection failed", "error", err)
		return
	}
	defer client.Close()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	pipe(client, clientBuf.Reader, up, upBuf)
}

func (r *Relay) token(ctx context.Context) (string, error) {
	if r.tokens == nil {
		return "", nil
	}
	return r.tokens.Get(ctx)
}

// dialConnect opens a tunnel to target through the pair proxy and returns the proxy's answer.
func (r *Relay) dialConnect(ctx context.Context, target, token string) (net.Conn, *bufio.Reader, *http.Response, error) {
	conn, err := r.dialer.DialContext(ctx, "tcp", r.upstream)
	if err != nil {
		return nil, nil, nil, err
	}
	out := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: http.Header{}}
	if token != "" {
		out.Header.Set("Proxy-Authorization", "Bearer "+token)
	}
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	buf := bufio.NewReader(conn)
	if err = out.Write(conn); err == nil {
		var resp *http.Response
		if resp, err = http.ReadResponse(buf, out); err == nil {
			_ = conn.SetDeadline(time.Time{})
			return conn, buf, resp, nil
		}
	}
	_ = conn.Close()
	return nil, nil, nil, err
}

// fail answers 407 while the relay holds no session token, and 502 when the pair proxy cannot be
// reached.
func (r *Relay) fail(w http.ResponseWriter, req *http.Request, err error) {
	if errors.Is(err, ErrNoToken) {
		r.log.Warn("refusing a request: no session token", "target", req.Host, "error", err)
		w.Header().Set("Proxy-Authenticate", `Bearer realm="agentd-relay"`)
		http.Error(w, "the relay holds no session token", http.StatusProxyAuthRequired)
		return
	}
	r.log.Warn("the pair proxy could not be reached", "target", req.Host, "error", err)
	http.Error(w, "the pair proxy could not be reached", http.StatusBadGateway)
}

func refusesToken(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusProxyAuthRequired
}

// writeResponse passes a proxy's refusal of a CONNECT to the client, headers included, so
// X-Iron-Proxy-Error reaches the tool.
func writeResponse(w http.ResponseWriter, resp *http.Response) {
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		if k != "Connection" && k != "Content-Length" {
			w.Header()[k] = vs
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 64<<10))
}

// pipe copies bytes both ways until each side has finished sending. Each reader may hold bytes
// already read off its connection.
func pipe(client net.Conn, fromClient io.Reader, up net.Conn, fromUp io.Reader) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, fromClient); closeWrite(up); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, fromUp); closeWrite(client); done <- struct{}{} }()
	<-done
	<-done
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

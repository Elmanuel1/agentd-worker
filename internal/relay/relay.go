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
	"strings"
	"sync"
	"time"
)

var handshakeTimeout = 30 * time.Second

// responseHeaderTimeout bounds the wait for an absolute-form response's headers, which include the
// origin's own time to answer, so it is longer than the handshake; the body streams unbounded.
var responseHeaderTimeout = 2 * time.Minute

// Handler forwards CONNECT and absolute-form http requests to the pair proxy. With no Tokens it
// forwards without a Bearer header.
type Handler struct {
	upstream string
	tokens   *Tokens
	log      *slog.Logger
	dialer   net.Dialer
	http     *httputil.ReverseProxy
}

func New(upstream string, tokens *Tokens, log *slog.Logger) *Handler {
	h := &Handler{upstream: upstream, tokens: tokens, log: log, dialer: net.Dialer{Timeout: handshakeTimeout}}
	base := &http.Transport{
		Proxy:                 http.ProxyURL(&url.URL{Scheme: "http", Host: upstream}),
		DialContext:           h.dialer.DialContext,
		DisableCompression:    true,
		TLSHandshakeTimeout:   handshakeTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
	}
	h.http = &httputil.ReverseProxy{
		// The client's Proxy-Authorization is a hop-by-hop header the reverse proxy drops; the
		// transport adds the Bearer one.
		Rewrite:       func(*httputil.ProxyRequest) {},
		Transport:     &bearerTransport{base: base, tokens: tokens},
		FlushInterval: -1,
		ErrorHandler:  h.fail,
	}
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	switch {
	case req.Method == http.MethodConnect:
		h.connect(w, req)
	case req.URL.IsAbs() && req.URL.Scheme == "http":
		h.http.ServeHTTP(w, req)
	default:
		http.Error(w, "the relay forwards CONNECT and absolute-form http requests only", http.StatusBadRequest)
	}
}

func (h *Handler) connect(w http.ResponseWriter, req *http.Request) {
	if _, _, err := net.SplitHostPort(req.Host); err != nil {
		http.Error(w, "CONNECT needs host:port", http.StatusBadRequest)
		return
	}
	ctx := req.Context()
	token := ""
	var err error
	if h.tokens != nil {
		token, err = h.tokens.Get(ctx)
	}
	if err != nil {
		h.fail(w, req, err)
		return
	}
	up, upBuf, resp, err := h.dialConnect(ctx, req.Host, token)
	retry := err == nil && h.tokens != nil && refusesToken(resp)
	if retry {
		_ = up.Close()
		token, err = h.tokens.Renew(ctx, token)
	}
	if retry && err == nil {
		up, upBuf, resp, err = h.dialConnect(ctx, req.Host, token)
	}
	if err != nil {
		h.fail(w, req, err)
		return
	}
	defer up.Close()
	if resp.StatusCode != http.StatusOK {
		stop := context.AfterFunc(ctx, func() { _ = up.Close() })
		defer stop()
		writeResponse(w, resp)
		return
	}
	_ = up.SetDeadline(time.Time{})
	client, clientBuf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		h.log.Warn("taking over the client connection failed", "error", err)
		return
	}
	defer client.Close()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	pipe(client, clientBuf.Reader, up, upBuf)
}

func (h *Handler) dialConnect(ctx context.Context, target, token string) (net.Conn, *bufio.Reader, *http.Response, error) {
	conn, err := h.dialer.DialContext(ctx, "tcp", h.upstream)
	if err != nil {
		return nil, nil, nil, err
	}
	out := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: http.Header{}}
	if token != "" {
		out.Header.Set("Proxy-Authorization", "Bearer "+token)
	}
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := out.Write(conn); err != nil {
		_ = conn.Close()
		return nil, nil, nil, err
	}
	buf := bufio.NewReader(conn)
	resp, err := http.ReadResponse(buf, out)
	if err != nil {
		_ = conn.Close()
		return nil, nil, nil, err
	}
	return conn, buf, resp, nil
}

// fail answers 407 while the relay holds no session token, and 502 when the pair proxy cannot be
// reached.
func (h *Handler) fail(w http.ResponseWriter, req *http.Request, err error) {
	if req.Context().Err() != nil {
		h.log.Debug("the client gave up before the pair proxy answered", "target", req.Host, "error", err)
		return
	}
	if errors.Is(err, ErrNoSessionToken) {
		h.log.Warn("refusing a request: no session token", "target", req.Host, "error", err)
		w.Header().Set("Proxy-Authenticate", `Bearer realm="agentd-relay"`)
		http.Error(w, "the relay holds no session token", http.StatusProxyAuthRequired)
		return
	}
	h.log.Warn("the pair proxy could not be reached", "target", req.Host, "error", err)
	http.Error(w, "the pair proxy could not be reached", http.StatusBadGateway)
}

// refusesToken reports a pair proxy's refusal of the session token: 407 tenant_token_required or
// tenant_token_invalid, or 401 tenant_token_expired. An origin's 401 carries no such header.
func refusesToken(resp *http.Response) bool {
	status := resp.StatusCode
	refused := status == http.StatusUnauthorized || status == http.StatusProxyAuthRequired
	return refused && strings.HasPrefix(resp.Header.Get("X-Iron-Proxy-Error"), "tenant_token_")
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
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = io.Copy(up, fromClient); closeWrite(up) })
	wg.Go(func() { _, _ = io.Copy(client, fromUp); closeWrite(client) })
	wg.Wait()
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

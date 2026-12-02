package relay

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// probeTimeout bounds one CONNECT, longer than the relay's token fetch.
const probeTimeout = 20 * time.Second

// Wait sends CONNECT target through the relay at addr until the pair proxy answers it, or ctx
// ends (EPC-24). A 200, or a 403 from the proxy's own policy (no X-Iron-Proxy-Error), shows the
// proxy is up and took the session token. It sends nothing inside the tunnel.
func Wait(ctx context.Context, addr, target string, every time.Duration) error {
	for {
		try, cancel := context.WithTimeout(ctx, probeTimeout)
		status, err := probe(try, addr, target)
		cancel()
		if err == nil && status == "" {
			return nil
		}
		if err != nil {
			status = err.Error()
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("no CONNECT through the pair proxy succeeded: last %s", status)
		case <-time.After(every):
		}
	}
}

// probe returns "" when the proxy answered the CONNECT, or else the status it got.
func probe(ctx context.Context, addr, target string) (string, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: http.Header{}}
	if err := req.Write(conn); err != nil {
		return "", err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()
	refusal := resp.Header.Get("X-Iron-Proxy-Error")
	if resp.StatusCode == http.StatusOK || (resp.StatusCode == http.StatusForbidden && refusal == "") {
		return "", nil
	}
	return strings.TrimSpace(resp.Status + " " + refusal), nil
}

package relay

import (
	"net/http"
)

// bearerTransport sends an absolute-form request to the pair proxy with the session token, and
// on the proxy's refusal of the token renews it and sends the request once more when its body can be replayed.
type bearerTransport struct {
	base   http.RoundTripper
	tokens *Tokens
}

func (t *bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.tokens == nil {
		return t.base.RoundTrip(req)
	}
	ctx := req.Context()
	token, err := t.tokens.Get(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := t.send(req, token)
	if err != nil || !refusesToken(resp) {
		return resp, err
	}
	if token, err = t.tokens.Renew(ctx, token); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	if req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
		return resp, nil
	}
	_ = resp.Body.Close()
	return t.send(req, token)
}

func (t *bearerTransport) send(req *http.Request, token string) (*http.Response, error) {
	out := req.Clone(req.Context())
	var err error
	if req.GetBody != nil {
		out.Body, err = req.GetBody()
	}
	if err != nil {
		return nil, err
	}
	out.Header.Set("Proxy-Authorization", "Bearer "+token)
	return t.base.RoundTrip(out)
}

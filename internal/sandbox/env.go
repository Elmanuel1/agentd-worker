package sandbox

import (
	"maps"
	"os"
	"slices"
	"strings"
)

// Env is the worker's environment: the container's own, then the session's variables, then what
// the sandbox sets over both.
type Env map[string]string

// NewEnv starts from os.Environ-style entries and adds the session's variables over them.
func NewEnv(base []string, session map[string]string) Env {
	e := Env{}
	for _, kv := range base {
		if k, v, ok := strings.Cut(kv, "="); ok {
			e[k] = v
		}
	}
	maps.Copy(e, session)
	return e
}

// UseRelay points tools at the relay, every spelling, and sends agentd's own host direct (IM-4).
func (e Env) UseRelay(relayURL, agentdHost string) {
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
		e[k] = relayURL
	}
	e["NO_PROXY"], e["no_proxy"] = agentdHost, agentdHost
}

// TrustProxyCA adds the proxy's CA to the system roots in a new bundle under dir, and points the
// usual TLS clients at it. An empty or missing CA file trusts nothing new.
func (e Env) TrustProxyCA(systemCA, proxyCA, dir string) error {
	ca, err := os.ReadFile(proxyCA)
	if err != nil || len(ca) == 0 {
		return nil
	}
	system, err := os.ReadFile(systemCA)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "ca-bundle-*.crt")
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(append(system, '\n'), ca...)); err != nil {
		return err
	}
	for _, k := range []string{"SSL_CERT_FILE", "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE"} {
		e[k] = f.Name()
	}
	e["NODE_EXTRA_CA_CERTS"] = proxyCA
	return nil
}

// Default sets k unless it is set already.
func (e Env) Default(k, v string) {
	if _, ok := e[k]; !ok {
		e[k] = v
	}
}

// List is the environment as exec takes it, in a stable order.
func (e Env) List() []string {
	out := make([]string, 0, len(e))
	for _, k := range slices.Sorted(maps.Keys(e)) {
		out = append(out, k+"="+e[k])
	}
	return out
}

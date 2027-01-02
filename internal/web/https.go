package web

import (
	"net"
	"net/http"
	"strings"
)

// With HTTPSOnly the login cookie needs https (Secure, __Host-, HSTS). A loopback Host keeps plain http,
// so the machine cannot lock itself out.

const hostCookiePrefix = "__Host-"

func (c Config) secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !(c.TrustForwardedProto || c.HTTPSOnly) || !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return false
	}
	// with trusted proxies the header counts only from them
	if c.HTTPSOnly && len(c.TrustedProxies) > 0 {
		peer, ok := parseHop(r.RemoteAddr)
		return ok && c.trustedProxy(peer)
	}
	return true
}

func loopbackName(host string) bool {
	h, _ := splitHost(host)
	ip := net.ParseIP(h)
	return h == "localhost" || (ip != nil && ip.IsLoopback())
}

// more than this machine
func ExternalHosts(allowed []string) bool {
	for _, h := range allowed {
		if !loopbackName(h) {
			return true
		}
	}
	return false
}

// false: the cookie is neither issued nor accepted
func (c Config) sessionCookieName(r *http.Request) (string, bool) {
	switch {
	case !c.HTTPSOnly:
		return authCookie, true
	case c.secure(r):
		return hostCookiePrefix + authCookie, true
	}
	return authCookie, loopbackName(r.Host)
}

// whatever the handler set
type noStore struct{ http.ResponseWriter }

func (w noStore) set() { w.Header().Set("Cache-Control", "no-store") }

func (w noStore) WriteHeader(code int) {
	w.set()
	w.ResponseWriter.WriteHeader(code)
}

func (w noStore) Write(b []byte) (int, error) {
	w.set()
	return w.ResponseWriter.Write(b)
}

func (w noStore) Flush() {
	w.set()
	http.NewResponseController(w.ResponseWriter).Flush()
}

func (w noStore) Unwrap() http.ResponseWriter { return w.ResponseWriter }

package web

import (
	"net"
	"net/http"
	"strings"
)

// Работа за TLS-прокси. С HTTPSOnly вход по cookie — только по https: cookie Secure с префиксом __Host-,
// ответы несут HSTS. Обращения по loopback-имени (по Host) остаются как без настройки, чтобы не
// запереться на самой машине.

const hostCookiePrefix = "__Host-"

func (c Config) secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !(c.TrustForwardedProto || c.HTTPSOnly) || !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return false
	}
	// Названы доверенные прокси — заголовку верим только от них.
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

// ExternalHosts — ALLOWED_HOSTS называет не только эту машину.
func ExternalHosts(allowed []string) bool {
	for _, h := range allowed {
		if !loopbackName(h) {
			return true
		}
	}
	return false
}

// sessionCookieName — под каким именем живёт вход этого запроса; false — по такому запросу cookie не выдаётся
// и не принимается.
func (c Config) sessionCookieName(r *http.Request) (string, bool) {
	switch {
	case !c.HTTPSOnly:
		return authCookie, true
	case c.secure(r):
		return hostCookiePrefix + authCookie, true
	}
	return authCookie, loopbackName(r.Host)
}

// noStore — ответы REST и MCP не хранит ни браузер, ни прокси, что бы ни поставил обработчик.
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

package web

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// comma separated addresses and CIDR networks
func ParseProxies(v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES: %q — не адрес и не сеть", s)
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

func parseHop(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	a, err := netip.ParseAddr(strings.Trim(s, "[]"))
	return a.Unmap(), err == nil
}

func (c Config) trustedProxy(a netip.Addr) bool {
	for _, p := range c.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// IPv6 limits the whole /64, which one host owns. IPv4 mapped into IPv6 is the address itself.
func limitKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if a = a.Unmap(); a.Is4() {
		return a.String()
	}
	p, _ := a.WithZone("").Prefix(64)
	return p.String()
}

const untrustedForwardedEvery = time.Hour

// otherwise all clients silently share one address
func (c Config) noteForwarded(r *http.Request) {
	if c.forwardedNoted == nil || r.Header.Get("X-Forwarded-For") == "" {
		return
	}
	peer, ok := parseHop(r.RemoteAddr)
	if !ok || c.trustedProxy(peer) {
		return
	}
	now := time.Now().UnixNano()
	if last := c.forwardedNoted.Load(); last != 0 && now-last < int64(untrustedForwardedEvery) {
		return
	}
	c.forwardedNoted.Store(now)
	log.Printf("X-Forwarded-For от %s не читается: адреса нет в TRUSTED_PROXIES (docs/setup.ru.md, «За TLS-прокси»)", peer)
}

// X-Forwarded-For counts only from a trusted proxy. Take the rightmost untrusted address, the client can
// write everything left of it.
func (c Config) clientIP(r *http.Request) string {
	peer, ok := parseHop(r.RemoteAddr)
	if !ok {
		return r.RemoteAddr
	}
	if !c.trustedProxy(peer) {
		return peer.String()
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, ok := parseHop(hops[i])
		if !ok {
			break
		}
		if peer = a; !c.trustedProxy(a) {
			break
		}
	}
	return peer.String()
}

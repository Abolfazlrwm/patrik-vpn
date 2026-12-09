// Package netutil extracts client addresses safely and reduces them to coarse,
// privacy-preserving prefixes before they are stored.
package netutil

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ClientIPResolver determines the client address, honouring X-Forwarded-For
// only when the direct peer is a configured trusted proxy.
type ClientIPResolver struct {
	Trusted []netip.Prefix
}

// ClientIP returns the best-effort client address of r.
func (c ClientIPResolver) ClientIP(r *http.Request) netip.Addr {
	peer := parseHostPort(r.RemoteAddr)
	if !peer.IsValid() || !c.isTrusted(peer) {
		return peer
	}
	// Walk X-Forwarded-For from the right, skipping trusted proxies.
	xff := r.Header.Values("X-Forwarded-For")
	var hops []string
	for _, h := range xff {
		hops = append(hops, strings.Split(h, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		addr = addr.Unmap()
		if !c.isTrusted(addr) {
			return addr
		}
	}
	return peer
}

func (c ClientIPResolver) isTrusted(a netip.Addr) bool {
	for _, p := range c.Trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func parseHostPort(hp string) netip.Addr {
	host, _, err := net.SplitHostPort(hp)
	if err != nil {
		host = hp
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

// Prefix truncates an address to /24 (IPv4) or /48 (IPv6). Stored security
// events use this instead of full addresses.
func Prefix(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	bits := 24
	if a.Is6() {
		bits = 48
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return ""
	}
	return p.String()
}

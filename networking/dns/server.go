package dns

import (
	"context"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	mdns "github.com/miekg/dns"
)

// Resolver answers local names and forwards everything else to upstreams in
// order. It never logs query names (no DNS logging on VPN nodes).
type Resolver struct {
	Upstreams []Upstream
	// Local maps lower-case FQDNs to fixed A/AAAA answers (e.g. the health name).
	Local map[string][]net.IP
	TTL   uint32

	mu      sync.Mutex
	servers []*mdns.Server
}

// ServeDNS implements mdns.Handler.
func (r *Resolver) ServeDNS(w mdns.ResponseWriter, req *mdns.Msg) {
	resp := r.Resolve(context.Background(), req)
	_ = w.WriteMsg(resp)
}

// Resolve answers one query.
func (r *Resolver) Resolve(ctx context.Context, req *mdns.Msg) *mdns.Msg {
	if len(req.Question) != 1 {
		m := new(mdns.Msg)
		m.SetRcode(req, mdns.RcodeFormatError)
		return m
	}
	q := req.Question[0]
	if ips, ok := r.Local[strings.ToLower(q.Name)]; ok {
		m := new(mdns.Msg)
		m.SetReply(req)
		m.Authoritative = true
		ttl := r.TTL
		if ttl == 0 {
			ttl = 30
		}
		for _, ip := range ips {
			hdr := mdns.RR_Header{Name: q.Name, Class: mdns.ClassINET, Ttl: ttl}
			if v4 := ip.To4(); v4 != nil && q.Qtype == mdns.TypeA {
				hdr.Rrtype = mdns.TypeA
				m.Answer = append(m.Answer, &mdns.A{Hdr: hdr, A: v4})
			} else if v4 == nil && q.Qtype == mdns.TypeAAAA {
				hdr.Rrtype = mdns.TypeAAAA
				m.Answer = append(m.Answer, &mdns.AAAA{Hdr: hdr, AAAA: ip})
			}
		}
		return m
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for _, u := range r.Upstreams {
		resp, err := Exchange(ctx, u, req)
		if err == nil {
			resp.Id = req.Id
			return resp
		}
		slog.Debug("dns upstream failed", "kind", u.Kind, "err", err)
	}
	m := new(mdns.Msg)
	m.SetRcode(req, mdns.RcodeServerFailure)
	return m
}

// Serve answers on a UDP packet conn and (optionally) a TCP listener until Close.
func (r *Resolver) Serve(pc net.PacketConn, l net.Listener) {
	r.mu.Lock()
	if pc != nil {
		s := &mdns.Server{PacketConn: pc, Handler: r, UDPSize: 1232}
		r.servers = append(r.servers, s)
		go func() { _ = s.ActivateAndServe() }()
	}
	if l != nil {
		s := &mdns.Server{Listener: l, Handler: r}
		r.servers = append(r.servers, s)
		go func() { _ = s.ActivateAndServe() }()
	}
	r.mu.Unlock()
}

// Close stops all servers.
func (r *Resolver) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.servers {
		_ = s.Shutdown()
	}
	r.servers = nil
}

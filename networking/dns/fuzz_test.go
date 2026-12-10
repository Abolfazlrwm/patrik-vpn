package dns

import (
	"context"
	"net"
	"testing"
	"time"

	mdns "github.com/miekg/dns"
)

// FuzzResolve: DNS queries reach the node resolver from any tunnel client.
// Arbitrary wire messages either fail to unpack or get a well-formed reply
// with the same ID — never a panic. Forwarding goes to an unreachable
// upstream so only the local and error paths are exercised.
func FuzzResolve(f *testing.F) {
	q := new(mdns.Msg)
	q.SetQuestion("health.patrik.internal.", mdns.TypeA)
	seed, _ := q.Pack()
	f.Add(seed)
	q.SetQuestion("example.com.", mdns.TypeAAAA)
	seed2, _ := q.Pack()
	f.Add(seed2)
	f.Add([]byte{0, 1, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0})
	r := &Resolver{
		Local:     map[string][]net.IP{"health.patrik.internal.": {net.IPv4(10, 64, 0, 1), net.ParseIP("fd64::1")}},
		Upstreams: []Upstream{{Kind: "udp", Address: "127.0.0.1:1"}},
	}
	f.Fuzz(func(t *testing.T, wire []byte) {
		req := new(mdns.Msg)
		if req.Unpack(wire) != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		resp := r.Resolve(ctx, req)
		if resp == nil {
			t.Fatal("nil response")
		}
		if resp.Id != req.Id {
			t.Fatalf("response id %d != query id %d", resp.Id, req.Id)
		}
		if _, err := resp.Pack(); err != nil {
			t.Fatalf("response cannot be packed: %v", err)
		}
	})
}

// FuzzParseUpstream: upstream specifications come from configuration.
func FuzzParseUpstream(f *testing.F) {
	for _, s := range []string{"https://dns.example/dns-query", "tls://1.1.1.1#cloudflare-dns.com", "tcp://[2001:db8::1]", "9.9.9.9", "udp://[::1]:5353"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		u, err := ParseUpstream(s)
		if err != nil {
			return
		}
		if u.Kind != "doh" {
			if _, _, err := net.SplitHostPort(u.Address); err != nil {
				t.Fatalf("%q -> address %q is not host:port: %v", s, u.Address, err)
			}
		}
	})
}

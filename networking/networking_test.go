package networking_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	mdns "github.com/miekg/dns"

	"github.com/patrikvpn/patrik-vpn/networking/cidr"
	pdns "github.com/patrikvpn/patrik-vpn/networking/dns"
	"github.com/patrikvpn/patrik-vpn/networking/engine"
	"github.com/patrikvpn/patrik-vpn/networking/platform"
	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/wireguard"
)

func prefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

func covers(set []netip.Prefix, a string) bool {
	addr := netip.MustParseAddr(a)
	return slices.ContainsFunc(set, func(p netip.Prefix) bool { return p.Contains(addr) })
}

func TestCIDRSubtract(t *testing.T) {
	got := cidr.Subtract(prefixes("0.0.0.0/0"), prefixes("10.0.0.0/8", "192.168.1.0/24"))
	for _, a := range []string{"8.8.8.8", "11.0.0.1", "192.168.0.255", "192.168.2.1", "255.255.255.254"} {
		if !covers(got, a) {
			t.Errorf("%s should be routed", a)
		}
	}
	for _, a := range []string{"10.1.2.3", "192.168.1.7"} {
		if covers(got, a) {
			t.Errorf("%s should be excluded", a)
		}
	}
	// No overlaps, minimal: subtracting nothing returns the input.
	if s := cidr.Subtract(prefixes("0.0.0.0/0", "::/0"), nil); len(s) != 2 {
		t.Fatalf("expected passthrough, got %v", s)
	}
	if s := cidr.Subtract(prefixes("10.0.0.0/8"), prefixes("0.0.0.0/0")); len(s) != 0 {
		t.Fatalf("fully excluded should be empty, got %v", s)
	}
	if n := cidr.Normalize(prefixes("10.0.0.0/25", "10.0.0.128/25", "10.0.0.5/32")); len(n) != 1 || n[0].String() != "10.0.0.0/24" {
		t.Fatalf("normalize: %v", n)
	}
}

func TestUAPIRoundTrip(t *testing.T) {
	k, _ := wgkeys.GeneratePrivate()
	port := 51820
	c := wireguard.Config{PrivateKey: &k, ListenPort: &port, ReplacePeers: true, Peers: []wireguard.PeerConfig{
		{PublicKey: k.Public(), Endpoint: "203.0.113.1:51820", AllowedIPs: prefixes("0.0.0.0/0", "::/0"), PersistentKeepalive: 25, ReplaceAllowedIPs: true},
		{PublicKey: k.Public(), Remove: true},
	}}
	u := c.UAPI()
	for _, want := range []string{"private_key=" + k.Hex(), "listen_port=51820", "replace_peers=true", "allowed_ip=0.0.0.0/0",
		"persistent_keepalive_interval=25", "remove=true", "endpoint=203.0.113.1:51820"} {
		if !strings.Contains(u, want) {
			t.Errorf("uapi missing %q:\n%s", want, u)
		}
	}
	if strings.Contains(u, k.String()) {
		t.Error("uapi must use hex keys")
	}
	pk, _ := wgkeys.ParseHex(k.Public().Hex())
	if pk != k.Public() {
		t.Fatal("hex round trip")
	}
}

func baseConfig() vpnconfig.TunnelConfig {
	k, _ := wgkeys.GeneratePrivate()
	return vpnconfig.TunnelConfig{
		Interface: vpnconfig.Interface{Addresses: []string{"10.64.0.2/32"}, DNS: []string{"10.64.0.1"}, MTU: 1380},
		Peer:      vpnconfig.Peer{PublicKey: k.Public().String(), Endpoint: "203.0.113.1:51820", AllowedIPs: []string{"0.0.0.0/0", "::/0"}},
	}
}

func TestRoutesIPv6LeakProtectionAndLAN(t *testing.T) {
	cfg := baseConfig()
	routes, err := engine.Routes(cfg, engine.Settings{BlockIPv6Leaks: true, AllowLAN: true})
	if err != nil {
		t.Fatal(err)
	}
	if !covers(routes, "8.8.8.8") || covers(routes, "192.168.1.10") || covers(routes, "224.0.0.251") {
		t.Fatalf("LAN/multicast handling wrong: %v", routes)
	}
	if !covers(routes, "2001:4860:4860::8888") {
		t.Fatal("IPv6 must be routed into the tunnel (leak protection) even without tunnel IPv6")
	}
	// The tunnel resolver sits in a private range; allowing LAN access must not
	// route DNS to the physical network.
	if !covers(routes, "10.64.0.1") || covers(routes, "10.1.2.3") {
		t.Fatalf("tunnel DNS must stay in the tunnel while other LAN ranges are excluded: %v", routes)
	}
	// Excluding the resolver's network explicitly still keeps DNS in the tunnel.
	routes, _ = engine.Routes(cfg, engine.Settings{SplitTunnel: engine.SplitTunnel{Mode: "exclude", CIDRs: []string{"10.64.0.0/16"}}})
	if !covers(routes, "10.64.0.1") || covers(routes, "10.64.0.9") {
		t.Fatalf("exclude list must not capture tunnel DNS: %v", routes)
	}
	// Exclude mode.
	routes, _ = engine.Routes(cfg, engine.Settings{SplitTunnel: engine.SplitTunnel{Mode: "exclude", CIDRs: []string{"8.8.8.0/24"}}})
	if covers(routes, "8.8.8.8") || !covers(routes, "1.1.1.1") {
		t.Fatalf("exclude mode: %v", routes)
	}
	// Include mode only routes the listed networks plus tunnel DNS.
	routes, _ = engine.Routes(cfg, engine.Settings{SplitTunnel: engine.SplitTunnel{Mode: "include", CIDRs: []string{"198.51.100.0/24"}}})
	if !covers(routes, "198.51.100.7") || !covers(routes, "10.64.0.1") || covers(routes, "1.1.1.1") {
		t.Fatalf("include mode: %v", routes)
	}
}

func TestValidateConfiguration(t *testing.T) {
	good := engine.ConnectRequest{Candidates: []engine.Candidate{{Config: baseConfig()}}}
	if err := engine.ValidateConfiguration(good, platform.Capabilities{}); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	bad := baseConfig()
	bad.Peer.Endpoint = "not-an-endpoint"
	if err := engine.ValidateConfiguration(engine.ConnectRequest{Candidates: []engine.Candidate{{Config: bad}}}, platform.Capabilities{}); err == nil {
		t.Fatal("bad endpoint accepted")
	}
	ks := good
	ks.Settings.KillSwitch = true
	err := engine.ValidateConfiguration(ks, platform.Capabilities{KillSwitch: false})
	if err == nil || !strings.Contains(err.Error(), "unsupported_feature") {
		t.Fatalf("kill switch on unsupported platform must be refused, got %v", err)
	}
	split := good
	split.Settings.SplitTunnel = engine.SplitTunnel{Mode: "include"}
	if engine.ValidateConfiguration(split, platform.Capabilities{}) == nil {
		t.Fatal("empty include list accepted")
	}
	if engine.ValidateConfiguration(engine.ConnectRequest{}, platform.Capabilities{}) == nil {
		t.Fatal("empty request accepted")
	}
}

func TestFirewallRuleRendering(t *testing.T) {
	p := platform.Policy{TunnelName: "patrik0", BlockNonTunnel: true, TunnelDNS: []netip.Addr{netip.MustParseAddr("10.64.0.1")},
		Allow: []platform.Endpoint{{Addr: netip.MustParseAddrPort("203.0.113.1:51820"), Proto: "udp"}}}
	nft := platform.NftRuleset(p)
	for _, want := range []string{"policy drop;", `oifname "patrik0" accept`, "ip daddr 203.0.113.1 udp dport 51820 accept",
		"th dport { 53, 853 } drop", "meta mark 0xca6c accept", "delete table inet patrikvpn"} {
		if !strings.Contains(nft, want) {
			t.Errorf("nft ruleset missing %q:\n%s", want, nft)
		}
	}
	if strings.Contains(nft, "192.168.0.0/16") {
		t.Error("LAN must be blocked unless allowed")
	}
	p.AllowLAN = true
	if !strings.Contains(platform.NftRuleset(p), "192.168.0.0/16") {
		t.Error("LAN allowance missing")
	}
	dnsOnly := platform.NftRuleset(platform.Policy{TunnelName: "patrik0", BlockNonTunnelDNS: true, TunnelDNS: p.TunnelDNS})
	if !strings.Contains(dnsOnly, "policy accept;") || !strings.Contains(dnsOnly, "th dport { 53, 853 } drop") {
		t.Errorf("strict-DNS-only ruleset wrong:\n%s", dnsOnly)
	}
	pf := platform.PfRules(platform.Policy{TunnelName: "utun5", BlockNonTunnel: true, TunnelDNS: p.TunnelDNS, Allow: p.Allow})
	for _, want := range []string{"pass quick on utun5 all", "pass out quick proto udp to 203.0.113.1 port 51820 keep state", "block drop quick all"} {
		if !strings.Contains(pf, want) {
			t.Errorf("pf rules missing %q:\n%s", want, pf)
		}
	}
}

// dnsHandler answers a.test -> 192.0.2.1.
var dnsHandler = mdns.HandlerFunc(func(w mdns.ResponseWriter, r *mdns.Msg) {
	m := new(mdns.Msg)
	m.SetReply(r)
	m.Answer = append(m.Answer, &mdns.A{Hdr: mdns.RR_Header{Name: r.Question[0].Name, Rrtype: mdns.TypeA, Class: mdns.ClassINET, Ttl: 5},
		A: net.ParseIP("192.0.2.1")})
	_ = w.WriteMsg(m)
})

func TestDNSOverTLSAndHTTPS(t *testing.T) {
	// DoH server (RFC 8484 POST).
	doh := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/dns-message" {
			http.Error(w, "bad request", 400)
			return
		}
		body, _ := io.ReadAll(r.Body)
		q := new(mdns.Msg)
		if err := q.Unpack(body); err != nil || q.Id != 0 {
			http.Error(w, "bad message", 400)
			return
		}
		resp := new(mdns.Msg)
		resp.SetReply(q)
		resp.Answer = append(resp.Answer, &mdns.A{Hdr: mdns.RR_Header{Name: q.Question[0].Name, Rrtype: mdns.TypeA, Class: mdns.ClassINET, Ttl: 5},
			A: net.ParseIP("192.0.2.2")})
		wire, _ := resp.Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(wire)
	}))
	defer doh.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ips, err := pdns.LookupA(ctx, pdns.Upstream{Kind: "doh", URL: doh.URL + "/dns-query", HTTPClient: doh.Client()}, "a.test")
	if err != nil || ips[0].String() != "192.0.2.2" {
		t.Fatalf("doh: %v %v", ips, err)
	}

	// DoT server using the same test certificate.
	cert := doh.TLS.Certificates[0]
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	srv := &mdns.Server{Listener: l, Handler: dnsHandler}
	go func() { _ = srv.ActivateAndServe() }()
	defer srv.Shutdown()
	pool := x509.NewCertPool()
	pool.AddCert(doh.Certificate())
	ips, err = pdns.LookupA(ctx, pdns.Upstream{Kind: "dot", Address: l.Addr().String(), TLSConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"}}, "a.test")
	if err != nil || ips[0].String() != "192.0.2.1" {
		t.Fatalf("dot: %v %v", ips, err)
	}
	// Untrusted certificate must fail (no silent downgrade).
	if _, err := pdns.LookupA(ctx, pdns.Upstream{Kind: "dot", Address: l.Addr().String(), ServerName: "example.com"}, "a.test"); err == nil {
		t.Fatal("dot with untrusted certificate succeeded")
	}
	up, _ := pdns.ParseUpstream("tls://9.9.9.9#dns.quad9.net")
	if up.Kind != "dot" || up.Address != "9.9.9.9:853" || up.ServerName != "dns.quad9.net" {
		t.Fatalf("parse upstream: %+v", up)
	}
}

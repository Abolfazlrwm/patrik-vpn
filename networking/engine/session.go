package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	mdns "github.com/miekg/dns"
	"golang.zx2c4.com/wireguard/conn"

	pdns "github.com/patrikvpn/patrik-vpn/networking/dns"
	"github.com/patrikvpn/patrik-vpn/networking/multihop"
	"github.com/patrikvpn/patrik-vpn/networking/platform"
	"github.com/patrikvpn/patrik-vpn/networking/transport"
	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/wireguard"
)

// session is one established tunnel (single or multi-hop).
type session struct {
	cand      Candidate
	transport transport.Transport
	outerDev  *wireguard.Device
	outerTun  *platform.NetstackTunnel
	tunnel    platform.Tunnel
	dev       *wireguard.Device
	peer      wgkeys.Key
	started   time.Time
}

func (s *session) close() {
	if s.dev != nil {
		s.dev.Close() // also closes the TUN device
	}
	if s.tunnel != nil {
		_ = s.tunnel.Close()
	}
	if s.outerDev != nil {
		s.outerDev.Close()
	}
	if s.transport != nil {
		_ = s.transport.Stop()
	}
}

func parseAddrs(list []string) []netip.Addr {
	out, _ := vpnconfig.Addrs(list)
	return out
}

// firewallPolicy builds the kill-switch / strict-DNS policy for a candidate.
func (e *Engine) firewallPolicy(tr transport.Transport, cfg vpnconfig.TunnelConfig, s Settings) platform.Policy {
	p := platform.Policy{TunnelName: e.opts.TunnelName, AllowLAN: s.AllowLAN, BlockNonTunnel: s.KillSwitch,
		BlockNonTunnelDNS: s.DNSMode == "tunnel_strict", TunnelDNS: parseAddrs(cfg.Interface.DNS)}
	for _, b := range tr.Bypass() {
		p.Allow = append(p.Allow, platform.Endpoint{Addr: b.Addr, Proto: b.Proto})
	}
	return p
}

// establish brings up one candidate. On error everything created is undone,
// except the firewall, whose lifetime is managed by the caller so that a
// failover never opens a window for leaks.
func (e *Engine) establish(ctx context.Context, cand Candidate, s Settings) (_ *session, err error) {
	key, err := e.opts.PrivateKey()
	if err != nil {
		return nil, &ConnectError{Code: "no_device_key", Err: err}
	}
	sess := &session{cand: cand, started: e.opts.Now()}
	defer func() {
		if err != nil {
			sess.close()
		}
	}()
	cfg := cand.Config
	first := cfg
	if cand.Entry != nil {
		first = *cand.Entry
	}
	sess.transport, err = transport.New(&first, e.opts.XrayBinary)
	if err != nil {
		return nil, &ConnectError{Code: "invalid_configuration", Err: err}
	}
	if s.KillSwitch || s.DNSMode == "tunnel_strict" {
		// Program the firewall (allowing only this transport's server) before
		// any tunnel traffic flows.
		if err := e.opts.Platform.Firewall().Apply(e.firewallPolicy(sess.transport, cfg, s)); err != nil {
			return nil, &ConnectError{Code: "firewall_failed", Err: err}
		}
	}
	endpoint, err := sess.transport.Start(ctx)
	if err != nil {
		return nil, &ConnectError{Code: "transport_failed", Err: err}
	}
	hsTimeout := s.HandshakeTimeout
	if hsTimeout == 0 {
		hsTimeout = 15 * time.Second
	}

	var bind conn.Bind
	peerEndpoint := endpoint
	if cand.Entry != nil {
		// Outer tunnel in userspace: it only carries the inner tunnel to the relay.
		if bind, err = e.openOuter(ctx, sess, *cand.Entry, endpoint, key, hsTimeout); err != nil {
			return nil, err
		}
		peerEndpoint = cfg.Peer.Endpoint
	}

	addrs, err := vpnconfig.Prefixes(cfg.Interface.Addresses)
	if err != nil {
		return nil, &ConnectError{Code: "invalid_configuration", Err: err}
	}
	routes, err := Routes(cfg, s)
	if err != nil {
		return nil, &ConnectError{Code: "invalid_configuration", Err: err}
	}
	var bypass []netip.Addr
	for _, b := range sess.transport.Bypass() {
		bypass = append(bypass, b.Addr.Addr())
	}
	mtu := cfg.Interface.MTU
	if s.MTU != 0 {
		mtu = min(s.MTU, max(mtu, 1280))
	}
	sess.tunnel, err = e.opts.Platform.OpenTunnel(platform.TunnelConfig{Name: e.opts.TunnelName, MTU: mtu, Addresses: addrs,
		Routes: routes, Bypass: bypass, DNS: parseAddrs(cfg.Interface.DNS), FwMark: e.opts.Platform.FwMark()})
	if err != nil {
		return nil, &ConnectError{Code: "tunnel_setup_failed", Err: err}
	}
	if s.KillSwitch || s.DNSMode == "tunnel_strict" {
		// Re-apply now that the interface exists: Windows binds the WFP permit
		// filter to the adapter LUID and macOS only now knows the utun name.
		pol := e.firewallPolicy(sess.transport, cfg, s)
		pol.TunnelName = sess.tunnel.Name()
		if err := e.opts.Platform.Firewall().Apply(pol); err != nil {
			return nil, &ConnectError{Code: "firewall_failed", Err: err}
		}
	}
	if bind == nil {
		bind = e.opts.Platform.Bind()
	}
	sess.dev = wireguard.New(sess.tunnel.Device(), bind, e.log, "main")
	if sess.peer, err = wgkeys.Parse(cfg.Peer.PublicKey); err != nil {
		return nil, &ConnectError{Code: "invalid_configuration", Err: err}
	}
	listen := 0
	var psk *wgkeys.Key
	if e.opts.PresharedKey != nil {
		psk = e.opts.PresharedKey()
	}
	wcfg := wireguard.Config{PrivateKey: &key, ListenPort: &listen, ReplacePeers: true, Peers: []wireguard.PeerConfig{{
		PublicKey: sess.peer, PresharedKey: psk, Endpoint: peerEndpoint, AllowedIPs: routes, ReplaceAllowedIPs: true,
		PersistentKeepalive: max(cfg.Peer.PersistentKeepalive, 15),
	}}}
	if mark := e.opts.Platform.FwMark(); mark != 0 {
		wcfg.FwMark = &mark
	}
	if err := sess.dev.Configure(wcfg); err != nil {
		return nil, &ConnectError{Code: "tunnel_setup_failed", Err: err}
	}
	started := e.opts.Now()
	if err := sess.dev.Up(); err != nil {
		return nil, &ConnectError{Code: "tunnel_setup_failed", Err: err}
	}
	hsCtx, cancel := context.WithTimeout(ctx, hsTimeout)
	defer cancel()
	if err := sess.dev.WaitHandshake(hsCtx, sess.peer, started); err != nil {
		return nil, &ConnectError{Code: "handshake_timeout", Err: fmt.Errorf("server %s did not complete the WireGuard handshake: %w", cfg.ServerName, err)}
	}
	if err := probeDNS(ctx, sess.tunnel.DialContext, cfg); err != nil {
		return nil, &ConnectError{Code: "tunnel_unhealthy", Err: err}
	}
	return sess, nil
}

func (e *Engine) openOuter(ctx context.Context, sess *session, entry vpnconfig.TunnelConfig, endpoint string, key wgkeys.Key, timeout time.Duration) (conn.Bind, error) {
	addrs, err := vpnconfig.Prefixes(entry.Interface.Addresses)
	if err != nil || len(addrs) == 0 {
		return nil, &ConnectError{Code: "invalid_configuration", Err: errors.New("entry interface addresses")}
	}
	sess.outerTun, err = platform.OpenNetstack(platform.TunnelConfig{Name: "outer", MTU: entry.Interface.MTU, Addresses: addrs})
	if err != nil {
		return nil, &ConnectError{Code: "tunnel_setup_failed", Err: err}
	}
	sess.outerDev = wireguard.New(sess.outerTun.Device(), e.opts.Platform.Bind(), e.log, "outer")
	pub, err := wgkeys.Parse(entry.Peer.PublicKey)
	if err != nil {
		return nil, &ConnectError{Code: "invalid_configuration", Err: err}
	}
	allowed, err := vpnconfig.Prefixes(entry.Peer.AllowedIPs)
	if err != nil {
		return nil, &ConnectError{Code: "invalid_configuration", Err: err}
	}
	listen := 0
	if err := sess.outerDev.Configure(wireguard.Config{PrivateKey: &key, ListenPort: &listen, ReplacePeers: true,
		Peers: []wireguard.PeerConfig{{PublicKey: pub, Endpoint: endpoint, AllowedIPs: allowed, ReplaceAllowedIPs: true,
			PersistentKeepalive: max(entry.Peer.PersistentKeepalive, 15)}}}); err != nil {
		return nil, &ConnectError{Code: "tunnel_setup_failed", Err: err}
	}
	started := e.opts.Now()
	if err := sess.outerDev.Up(); err != nil {
		return nil, &ConnectError{Code: "tunnel_setup_failed", Err: err}
	}
	hsCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := sess.outerDev.WaitHandshake(hsCtx, pub, started); err != nil {
		return nil, &ConnectError{Code: "handshake_timeout", Err: fmt.Errorf("multi-hop entry %s: %w", entry.ServerName, err)}
	}
	return multihop.NewBind(sess.outerTun.Net, addrs[0].Addr()), nil
}

// probeDNS resolves the node's health name through the tunnel resolver,
// proving bidirectional traffic and working DNS inside the tunnel.
func probeDNS(ctx context.Context, dial pdns.DialFunc, cfg vpnconfig.TunnelConfig) error {
	if cfg.Health.DNSProbeName == "" || len(cfg.Interface.DNS) == 0 {
		return nil
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, err := pdns.LookupA(pctx, pdns.Upstream{Kind: "udp", Address: net.JoinHostPort(cfg.Interface.DNS[0], "53"), Dial: dial},
			cfg.Health.DNSProbeName)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
	}
	return fmt.Errorf("dns through tunnel failed: %w", lastErr)
}

// queryThroughTunnel is used by diagnostics to resolve arbitrary names.
func queryThroughTunnel(ctx context.Context, dial pdns.DialFunc, server, name string) (*mdns.Msg, time.Duration, error) {
	q := new(mdns.Msg)
	q.SetQuestion(mdns.Fqdn(name), mdns.TypeA)
	q.RecursionDesired = true
	start := time.Now()
	r, err := pdns.Exchange(ctx, pdns.Upstream{Kind: "udp", Address: net.JoinHostPort(server, "53"), Dial: dial}, q)
	return r, time.Since(start), err
}

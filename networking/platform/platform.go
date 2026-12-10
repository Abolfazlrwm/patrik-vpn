// Package platform abstracts operating-system networking: creating the tunnel
// interface, addresses, routes, DNS and the kill-switch firewall. Real
// implementations exist for Windows (Wintun + IP Helper + WFP), Linux
// (TUN + iproute2 + nftables + systemd-resolved) and macOS (utun + route + pf);
// the userspace netstack implementation is used by tests and multi-hop.
package platform

import (
	"context"
	"errors"
	"net"
	"net/netip"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun"
)

// ErrUnsupported is returned for features a platform cannot provide.
var ErrUnsupported = errors.New("platform: not supported on this platform")

// Capabilities describe what a platform implementation really provides.
type Capabilities struct {
	KillSwitch     bool `json:"kill_switch"`
	StrictDNS      bool `json:"strict_dns"`
	DNSControl     bool `json:"dns_control"`
	IPv6           bool `json:"ipv6"`
	AppSplitTunnel bool `json:"app_split_tunnel"`
	CIDRSplit      bool `json:"cidr_split_tunnel"`
	RequiresAdmin  bool `json:"requires_admin"`
}

// TunnelConfig describes the OS tunnel interface.
type TunnelConfig struct {
	Name      string
	MTU       int
	Addresses []netip.Prefix
	Routes    []netip.Prefix // prefixes routed into the tunnel
	Bypass    []netip.Addr   // remote transport addresses kept on the physical path
	DNS       []netip.Addr
	FwMark    uint32 // Linux policy routing mark of the WireGuard socket
}

// Tunnel is an open tunnel interface.
type Tunnel interface {
	// Device is handed to wireguard-go, which closes it.
	Device() tun.Device
	// DialContext dials through the tunnel (health probes).
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
	// Close undoes routes and DNS changes.
	Close() error
	// Name of the interface.
	Name() string
}

// Endpoint is a remote address the firewall must allow outside the tunnel.
type Endpoint struct {
	Addr  netip.AddrPort
	Proto string
}

// Policy is the firewall policy of the kill switch.
type Policy struct {
	TunnelName string
	Allow      []Endpoint
	AllowLAN   bool
	// BlockNonTunnel blocks everything not using the tunnel (kill switch).
	BlockNonTunnel bool
	// BlockNonTunnelDNS blocks DNS to any server except TunnelDNS (strict DNS).
	BlockNonTunnelDNS bool
	TunnelDNS         []netip.Addr
}

// LeftoverCleaner is implemented by platforms that can remove system state a
// session left behind when it ended without Close (crash, kill -9): policy
// routes, rules and DNS changes. It never touches the kill-switch firewall.
type LeftoverCleaner interface {
	CleanupLeftovers() error
}

// Firewall enforces a Policy.
type Firewall interface {
	Apply(p Policy) error
	Clear() error
	Active() bool
}

// Platform is one OS integration.
type Platform interface {
	Name() string
	Capabilities() Capabilities
	OpenTunnel(cfg TunnelConfig) (Tunnel, error)
	Firewall() Firewall
	// Bind returns the UDP bind for the WireGuard device.
	Bind() conn.Bind
	// SystemDNS reports DNS servers configured outside the tunnel (best effort).
	SystemDNS() ([]netip.Addr, error)
	// FwMark is the socket mark WireGuard must use (Linux policy routing), or 0.
	FwMark() uint32
}

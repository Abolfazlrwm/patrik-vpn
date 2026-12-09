package platform

import (
	"context"
	"net"
	"net/netip"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// Netstack is a userspace platform: the tunnel terminates in gVisor's TCP/IP
// stack inside the process. Nothing on the host is changed, so it needs no
// privileges. It provides no kill switch (there is no host traffic to block).
type Netstack struct{}

// Name implements Platform.
func (Netstack) Name() string { return "netstack" }

// Capabilities implements Platform.
func (Netstack) Capabilities() Capabilities {
	return Capabilities{IPv6: true, CIDRSplit: true}
}

// NetstackTunnel exposes the userspace network of an open tunnel.
type NetstackTunnel struct {
	dev  tun.Device
	Net  *netstack.Net
	name string
}

// OpenTunnel implements Platform.
func (Netstack) OpenTunnel(cfg TunnelConfig) (Tunnel, error) {
	return OpenNetstack(cfg)
}

// OpenNetstack creates a userspace tunnel.
func OpenNetstack(cfg TunnelConfig) (*NetstackTunnel, error) {
	addrs := make([]netip.Addr, 0, len(cfg.Addresses))
	for _, p := range cfg.Addresses {
		addrs = append(addrs, p.Addr())
	}
	mtu := cfg.MTU
	if mtu == 0 {
		mtu = 1420
	}
	dev, tnet, err := netstack.CreateNetTUN(addrs, cfg.DNS, mtu)
	if err != nil {
		return nil, err
	}
	return &NetstackTunnel{dev: dev, Net: tnet, name: cfg.Name}, nil
}

// Device implements Tunnel.
func (t *NetstackTunnel) Device() tun.Device { return t.dev }

// DialContext implements Tunnel.
func (t *NetstackTunnel) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return t.Net.DialContext(ctx, network, address)
}

// Close implements Tunnel (nothing to undo on the host).
func (t *NetstackTunnel) Close() error { return nil }

// Name implements Tunnel.
func (t *NetstackTunnel) Name() string { return t.name }

// Firewall implements Platform.
func (Netstack) Firewall() Firewall { return unsupportedFirewall{} }

// Bind implements Platform.
func (Netstack) Bind() conn.Bind { return conn.NewDefaultBind() }

// SystemDNS implements Platform.
func (Netstack) SystemDNS() ([]netip.Addr, error) { return nil, ErrUnsupported }

// FwMark implements Platform.
func (Netstack) FwMark() uint32 { return 0 }

type unsupportedFirewall struct{}

func (unsupportedFirewall) Apply(Policy) error { return ErrUnsupported }
func (unsupportedFirewall) Clear() error       { return nil }
func (unsupportedFirewall) Active() bool       { return false }

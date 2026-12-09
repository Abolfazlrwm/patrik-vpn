// Package transport selects how WireGuard packets reach a node: directly over
// UDP, or wrapped in an Xray VLESS stream for restrictive networks.
package transport

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"

	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
	"github.com/patrikvpn/patrik-vpn/networking/xray"
)

// Bypass is a remote address that must stay reachable outside the tunnel.
type Bypass struct {
	Addr  netip.AddrPort
	Proto string // udp | tcp
}

// Transport prepares the path for WireGuard packets.
type Transport interface {
	// Start returns the endpoint WireGuard must send to.
	Start(ctx context.Context) (string, error)
	// Bypass lists the remote addresses used by this transport.
	Bypass() []Bypass
	// Err returns a non-nil error once the transport failed (e.g. xray exited).
	Err() error
	Stop() error
	Kind() string
}

// New creates the transport described by cfg.
func New(cfg *vpnconfig.TunnelConfig, xrayBinary string) (Transport, error) {
	switch cfg.Transport.Type {
	case "", vpnconfig.TransportUDP:
		ap, err := netip.ParseAddrPort(cfg.Peer.Endpoint)
		if err != nil {
			return nil, fmt.Errorf("transport: endpoint: %w", err)
		}
		return &direct{endpoint: ap}, nil
	case vpnconfig.TransportVLESS:
		if cfg.Transport.VLESS == nil {
			return nil, fmt.Errorf("transport: vless parameters missing")
		}
		ap, err := netip.ParseAddrPort(cfg.Peer.Endpoint)
		if err != nil {
			return nil, fmt.Errorf("transport: endpoint: %w", err)
		}
		addr, err := netip.ParseAddr(cfg.Transport.VLESS.Address)
		if err != nil {
			return nil, fmt.Errorf("transport: vless address must be an IP: %w", err)
		}
		return &vless{cfg: cfg.Transport.VLESS, server: netip.AddrPortFrom(addr, uint16(cfg.Transport.VLESS.Port)),
			wgPort: int(ap.Port()), binary: xrayBinary}, nil
	default:
		return nil, fmt.Errorf("transport: unsupported type %q", cfg.Transport.Type)
	}
}

type direct struct{ endpoint netip.AddrPort }

func (d *direct) Start(context.Context) (string, error) { return d.endpoint.String(), nil }
func (d *direct) Bypass() []Bypass                      { return []Bypass{{Addr: d.endpoint, Proto: "udp"}} }
func (d *direct) Err() error                            { return nil }
func (d *direct) Stop() error                           { return nil }
func (d *direct) Kind() string                          { return vpnconfig.TransportUDP }

type vless struct {
	cfg    *vpnconfig.VLESS
	server netip.AddrPort
	wgPort int
	binary string
	proc   *xray.Process
	local  int
}

func (v *vless) Start(ctx context.Context) (string, error) {
	bin, err := xray.FindBinary(v.binary)
	if err != nil {
		return "", err
	}
	target := net.JoinHostPort("127.0.0.1", strconv.Itoa(v.wgPort))
	p, port, err := xray.StartOnFreePort(ctx, bin, "udp", func(port int) ([]byte, error) {
		return xray.ClientConfig(v.cfg, port, target)
	})
	if err != nil {
		return "", err
	}
	v.proc, v.local = p, port
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), nil
}

func (v *vless) Bypass() []Bypass { return []Bypass{{Addr: v.server, Proto: "tcp"}} }

func (v *vless) Err() error {
	if v.proc != nil && v.proc.Exited() {
		return fmt.Errorf("xray transport exited: %s", v.proc.Output())
	}
	return nil
}

func (v *vless) Stop() error {
	if v.proc == nil {
		return nil
	}
	return v.proc.Stop()
}

func (v *vless) Kind() string { return vpnconfig.TransportVLESS }

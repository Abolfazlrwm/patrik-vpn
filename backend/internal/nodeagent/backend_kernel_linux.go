//go:build linux

package nodeagent

import (
	"fmt"
	"net"
	"net/netip"

	"golang.zx2c4.com/wireguard/wgctrl"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/wireguard"
)

// Kernel drives an existing kernel WireGuard interface (created and addressed
// by the provisioning playbook) through netlink. Services bind to the gateway
// addresses assigned to that interface.
type Kernel struct {
	iface  string
	key    wgkeys.Key
	client *wgctrl.Client
}

// NewKernel configures the private key and port of an existing interface.
func NewKernel(iface string, key wgkeys.Key, port int) (Backend, error) {
	c, err := wgctrl.New()
	if err != nil {
		return nil, err
	}
	if _, err := c.Device(iface); err != nil {
		c.Close()
		return nil, fmt.Errorf("wireguard interface %q: %w (create it with: ip link add %s type wireguard)", iface, err, iface)
	}
	pk := wgtypes.Key(key)
	if err := c.ConfigureDevice(iface, wgtypes.Config{PrivateKey: &pk, ListenPort: &port}); err != nil {
		c.Close()
		return nil, err
	}
	return &Kernel{iface: iface, key: key, client: c}, nil
}

func (k *Kernel) current() ([]wireguard.PeerStatus, error) {
	d, err := k.client.Device(k.iface)
	if err != nil {
		return nil, err
	}
	out := make([]wireguard.PeerStatus, 0, len(d.Peers))
	for _, p := range d.Peers {
		ps := wireguard.PeerStatus{PublicKey: wgkeys.Key(p.PublicKey), RxBytes: uint64(p.ReceiveBytes), TxBytes: uint64(p.TransmitBytes),
			LastHandshake: p.LastHandshakeTime}
		for _, ipn := range p.AllowedIPs {
			if pf, ok := netipPrefix(ipn); ok {
				ps.AllowedIPs = append(ps.AllowedIPs, pf)
			}
		}
		out = append(out, ps)
	}
	return out, nil
}

// PublicKey implements Backend.
func (k *Kernel) PublicKey() wgkeys.Key { return k.key.Public() }

// Apply implements Backend.
func (k *Kernel) Apply(peers []Peer) error {
	cur, err := k.current()
	if err != nil {
		return err
	}
	changes, err := diffPeers(cur, peers)
	if err != nil || len(changes) == 0 {
		return err
	}
	cfg := wgtypes.Config{}
	for _, c := range changes {
		pc := wgtypes.PeerConfig{PublicKey: wgtypes.Key(c.PublicKey), Remove: c.Remove, ReplaceAllowedIPs: c.ReplaceAllowedIPs}
		for _, p := range c.AllowedIPs {
			pc.AllowedIPs = append(pc.AllowedIPs, net.IPNet{IP: p.Addr().AsSlice(), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())})
		}
		cfg.Peers = append(cfg.Peers, pc)
	}
	return k.client.ConfigureDevice(k.iface, cfg)
}

// Stats implements Backend.
func (k *Kernel) Stats() ([]PeerStat, error) {
	cur, err := k.current()
	if err != nil {
		return nil, err
	}
	return toStats(cur), nil
}

// ListenUDP implements Backend.
func (k *Kernel) ListenUDP(addr netip.AddrPort) (net.PacketConn, error) {
	return net.ListenUDP("udp", net.UDPAddrFromAddrPort(addr))
}

// ListenTCP implements Backend.
func (k *Kernel) ListenTCP(addr netip.AddrPort) (net.Listener, error) {
	return net.ListenTCP("tcp", net.TCPAddrFromAddrPort(addr))
}

// Close implements Backend.
func (k *Kernel) Close() error { return k.client.Close() }

func netipPrefix(n net.IPNet) (netip.Prefix, bool) {
	a, ok := netip.AddrFromSlice(n.IP)
	if !ok {
		return netip.Prefix{}, false
	}
	ones, _ := n.Mask.Size()
	return netip.PrefixFrom(a.Unmap(), ones), true
}

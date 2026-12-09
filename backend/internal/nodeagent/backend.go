// Package nodeagent runs on every VPN node. It enrolls with the control plane,
// keeps the WireGuard peer set in sync (long-poll pull model, no inbound
// management port), reports heartbeats, and runs the in-tunnel DNS resolver,
// the latency ping listener and multi-hop relays.
package nodeagent

import (
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun/netstack"

	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/wireguard"
)

// Peer is a desired WireGuard peer.
type Peer struct {
	PublicKey  string   `json:"public_key"`
	AllowedIPs []string `json:"allowed_ips"`
}

// PeerStat is a per-peer counter snapshot.
type PeerStat struct {
	PublicKey     string     `json:"public_key"`
	RxBytes       int64      `json:"rx_bytes"`
	TxBytes       int64      `json:"tx_bytes"`
	LastHandshake *time.Time `json:"last_handshake"`
}

// Backend is the node's WireGuard data plane.
type Backend interface {
	PublicKey() wgkeys.Key
	Apply(peers []Peer) error
	Stats() ([]PeerStat, error)
	// ListenUDP/ListenTCP bind services to addresses inside the tunnel network.
	ListenUDP(addr netip.AddrPort) (net.PacketConn, error)
	ListenTCP(addr netip.AddrPort) (net.Listener, error)
	Close() error
}

// diffPeers computes peer changes without disturbing unchanged sessions.
func diffPeers(current []wireguard.PeerStatus, desired []Peer) ([]wireguard.PeerConfig, error) {
	want := map[wgkeys.Key][]netip.Prefix{}
	for _, p := range desired {
		k, err := wgkeys.Parse(p.PublicKey)
		if err != nil {
			return nil, fmt.Errorf("peer key: %w", err)
		}
		var ips []netip.Prefix
		for _, a := range p.AllowedIPs {
			pf, err := netip.ParsePrefix(a)
			if err != nil {
				return nil, fmt.Errorf("peer allowed ip: %w", err)
			}
			ips = append(ips, pf)
		}
		want[k] = ips
	}
	var changes []wireguard.PeerConfig
	have := map[wgkeys.Key]bool{}
	for _, c := range current {
		have[c.PublicKey] = true
		ips, ok := want[c.PublicKey]
		if !ok {
			changes = append(changes, wireguard.PeerConfig{PublicKey: c.PublicKey, Remove: true})
			continue
		}
		if !samePrefixes(c.AllowedIPs, ips) {
			changes = append(changes, wireguard.PeerConfig{PublicKey: c.PublicKey, AllowedIPs: ips, ReplaceAllowedIPs: true})
		}
	}
	for k, ips := range want {
		if !have[k] {
			changes = append(changes, wireguard.PeerConfig{PublicKey: k, AllowedIPs: ips, ReplaceAllowedIPs: true})
		}
	}
	return changes, nil
}

func samePrefixes(a, b []netip.Prefix) bool {
	if len(a) != len(b) {
		return false
	}
	set := map[netip.Prefix]bool{}
	for _, p := range a {
		set[p.Masked()] = true
	}
	for _, p := range b {
		if !set[p.Masked()] {
			return false
		}
	}
	return true
}

func toStats(peers []wireguard.PeerStatus) []PeerStat {
	out := make([]PeerStat, 0, len(peers))
	for _, p := range peers {
		s := PeerStat{PublicKey: p.PublicKey.String(), RxBytes: int64(p.RxBytes), TxBytes: int64(p.TxBytes)}
		if !p.LastHandshake.IsZero() {
			hs := p.LastHandshake.UTC()
			s.LastHandshake = &hs
		}
		out = append(out, s)
	}
	return out
}

// Userspace is a wireguard-go node whose tunnel network is a userspace stack.
// It needs no privileges and is used for tests, labs and CI. It does not
// forward traffic to the Internet (no NAT); production nodes use the kernel
// backend with nftables masquerading.
type Userspace struct {
	key wgkeys.Key
	dev *wireguard.Device
	Net *netstack.Net
}

// NewUserspace starts a userspace node device listening on UDP port. bind may
// restrict the listening address (nil listens on all interfaces).
func NewUserspace(key wgkeys.Key, port int, gateways []netip.Addr, bind conn.Bind, logger *slog.Logger) (*Userspace, error) {
	tunDev, tnet, err := netstack.CreateNetTUN(gateways, nil, 1420)
	if err != nil {
		return nil, err
	}
	dev := wireguard.New(tunDev, bind, logger, "node")
	if err := dev.Configure(wireguard.Config{PrivateKey: &key, ListenPort: &port}); err != nil {
		dev.Close()
		return nil, err
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return nil, err
	}
	return &Userspace{key: key, dev: dev, Net: tnet}, nil
}

// PublicKey implements Backend.
func (u *Userspace) PublicKey() wgkeys.Key { return u.key.Public() }

// Apply implements Backend.
func (u *Userspace) Apply(peers []Peer) error {
	cur, err := u.dev.Peers()
	if err != nil {
		return err
	}
	changes, err := diffPeers(cur, peers)
	if err != nil || len(changes) == 0 {
		return err
	}
	return u.dev.Configure(wireguard.Config{Peers: changes})
}

// Stats implements Backend.
func (u *Userspace) Stats() ([]PeerStat, error) {
	peers, err := u.dev.Peers()
	if err != nil {
		return nil, err
	}
	return toStats(peers), nil
}

// Peers returns the full runtime peer state (including endpoints).
func (u *Userspace) Peers() ([]wireguard.PeerStatus, error) { return u.dev.Peers() }

// ListenUDP implements Backend.
func (u *Userspace) ListenUDP(addr netip.AddrPort) (net.PacketConn, error) {
	return u.Net.ListenUDPAddrPort(addr)
}

// ListenTCP implements Backend.
func (u *Userspace) ListenTCP(addr netip.AddrPort) (net.Listener, error) {
	return u.Net.ListenTCPAddrPort(addr)
}

// Close implements Backend.
func (u *Userspace) Close() error {
	u.dev.Close()
	return nil
}

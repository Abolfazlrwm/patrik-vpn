// Package wireguard wraps the official wireguard-go implementation: device
// lifecycle, configuration through the cross-platform UAPI, and statistics.
package wireguard

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"

	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
)

// Device is a running WireGuard device.
type Device struct {
	dev *device.Device
}

// New creates a device on tunDev using bind (nil = default UDP bind).
func New(tunDev tun.Device, bind conn.Bind, logger *slog.Logger, name string) *Device {
	if bind == nil {
		bind = conn.NewDefaultBind()
	}
	if logger == nil {
		logger = slog.Default()
	}
	l := &device.Logger{
		Verbosef: func(format string, args ...any) {
			logger.Debug(fmt.Sprintf(format, args...), "wg", name)
		},
		Errorf: func(format string, args ...any) {
			logger.Warn(fmt.Sprintf(format, args...), "wg", name)
		},
	}
	return &Device{dev: device.NewDevice(tunDev, bind, l)}
}

// PeerConfig configures one peer.
type PeerConfig struct {
	PublicKey wgkeys.Key
	// PresharedKey is the optional symmetric key mixed into the handshake
	// (post-quantum hardening used by many WireGuard servers). Secret.
	PresharedKey        *wgkeys.Key
	Endpoint            string // ip:port, optional
	AllowedIPs          []netip.Prefix
	PersistentKeepalive int
	ReplaceAllowedIPs   bool
	Remove              bool
}

// Config is applied with Configure.
type Config struct {
	PrivateKey   *wgkeys.Key
	ListenPort   *int
	FwMark       *uint32
	ReplacePeers bool
	Peers        []PeerConfig
}

// UAPI renders the configuration in the WireGuard cross-platform UAPI format.
func (c Config) UAPI() string {
	var b strings.Builder
	if c.PrivateKey != nil {
		fmt.Fprintf(&b, "private_key=%s\n", c.PrivateKey.Hex())
	}
	if c.ListenPort != nil {
		fmt.Fprintf(&b, "listen_port=%d\n", *c.ListenPort)
	}
	if c.FwMark != nil {
		fmt.Fprintf(&b, "fwmark=%d\n", *c.FwMark)
	}
	if c.ReplacePeers {
		b.WriteString("replace_peers=true\n")
	}
	for _, p := range c.Peers {
		fmt.Fprintf(&b, "public_key=%s\n", p.PublicKey.Hex())
		if p.Remove {
			b.WriteString("remove=true\n")
			continue
		}
		if p.PresharedKey != nil {
			fmt.Fprintf(&b, "preshared_key=%s\n", p.PresharedKey.Hex())
		}
		if p.Endpoint != "" {
			fmt.Fprintf(&b, "endpoint=%s\n", p.Endpoint)
		}
		if p.PersistentKeepalive > 0 {
			fmt.Fprintf(&b, "persistent_keepalive_interval=%d\n", p.PersistentKeepalive)
		}
		if p.ReplaceAllowedIPs {
			b.WriteString("replace_allowed_ips=true\n")
		}
		for _, a := range p.AllowedIPs {
			fmt.Fprintf(&b, "allowed_ip=%s\n", a.Masked())
		}
	}
	return b.String()
}

// Configure applies c.
func (d *Device) Configure(c Config) error { return d.dev.IpcSet(c.UAPI()) }

// Up brings the device up (and triggers handshakes for keepalive peers).
func (d *Device) Up() error { return d.dev.Up() }

// Close tears the device down, closing the TUN and bind.
func (d *Device) Close() { d.dev.Close() }

// BindUpdate re-opens sockets after a network change (roaming).
func (d *Device) BindUpdate() error { return d.dev.BindUpdate() }

// ListenPort returns the UDP port the device is bound to.
func (d *Device) ListenPort() (int, error) {
	raw, err := d.dev.IpcGet()
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(raw, "\n") {
		if v, ok := strings.CutPrefix(line, "listen_port="); ok {
			return strconv.Atoi(v)
		}
	}
	return 0, fmt.Errorf("wireguard: listen port unknown")
}

// PeerStatus is the runtime state of a peer.
type PeerStatus struct {
	PublicKey     wgkeys.Key
	Endpoint      string
	RxBytes       uint64
	TxBytes       uint64
	LastHandshake time.Time // zero if never
	AllowedIPs    []netip.Prefix
}

// Peers returns the runtime state of every peer.
func (d *Device) Peers() ([]PeerStatus, error) {
	raw, err := d.dev.IpcGet()
	if err != nil {
		return nil, err
	}
	return parseUAPI(raw)
}

func parseUAPI(raw string) ([]PeerStatus, error) {
	var peers []PeerStatus
	var cur *PeerStatus
	var hsSec, hsNsec int64
	flush := func() {
		if cur != nil {
			if hsSec != 0 || hsNsec != 0 {
				cur.LastHandshake = time.Unix(hsSec, hsNsec)
			}
			peers = append(peers, *cur)
		}
	}
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		switch k {
		case "public_key":
			flush()
			key, err := wgkeys.ParseHex(v)
			if err != nil {
				return nil, err
			}
			cur = &PeerStatus{PublicKey: key}
			hsSec, hsNsec = 0, 0
		case "endpoint":
			if cur != nil {
				cur.Endpoint = v
			}
		case "rx_bytes":
			if cur != nil {
				cur.RxBytes, _ = strconv.ParseUint(v, 10, 64)
			}
		case "tx_bytes":
			if cur != nil {
				cur.TxBytes, _ = strconv.ParseUint(v, 10, 64)
			}
		case "last_handshake_time_sec":
			hsSec, _ = strconv.ParseInt(v, 10, 64)
		case "last_handshake_time_nsec":
			hsNsec, _ = strconv.ParseInt(v, 10, 64)
		case "allowed_ip":
			if cur != nil {
				if p, err := netip.ParsePrefix(v); err == nil {
					cur.AllowedIPs = append(cur.AllowedIPs, p)
				}
			}
		}
	}
	flush()
	return peers, sc.Err()
}

// Peer returns one peer's status.
func (d *Device) Peer(pub wgkeys.Key) (PeerStatus, bool, error) {
	peers, err := d.Peers()
	if err != nil {
		return PeerStatus{}, false, err
	}
	for _, p := range peers {
		if p.PublicKey == pub {
			return p, true, nil
		}
	}
	return PeerStatus{}, false, nil
}

// WaitHandshake blocks until the peer completed a handshake after since.
func (d *Device) WaitHandshake(ctx context.Context, pub wgkeys.Key, since time.Time) error {
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		p, ok, err := d.Peer(pub)
		if err != nil {
			return err
		}
		if ok && !p.LastHandshake.IsZero() && !p.LastHandshake.Before(since.Truncate(time.Second)) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wireguard: no handshake with peer: %w", ctx.Err())
		case <-t.C:
		}
	}
}

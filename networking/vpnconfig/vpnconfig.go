// Package vpnconfig defines the tunnel configuration exchanged between the
// control plane and clients. It contains PUBLIC parameters only: the client's
// WireGuard private key is generated and kept on the device and is never part
// of this structure.
package vpnconfig

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// Protocol identifiers.
const (
	ProtoWireGuard        = "wireguard"
	ProtoWGVLESSReality   = "wireguard-vless-reality"
	ProtoWGVLESSTLS       = "wireguard-vless-tls"
	ProtoWGVLESSWebSocket = "wireguard-vless-ws"
	ProtoOpenVPNUDP       = "openvpn-udp"
	ProtoOpenVPNTCP       = "openvpn-tcp"
)

// Transport types.
const (
	TransportUDP   = "udp"
	TransportVLESS = "vless"
)

// TunnelConfig describes one WireGuard tunnel to one node.
type TunnelConfig struct {
	ConfigID    string    `json:"config_id"`
	ServerID    string    `json:"server_id"`
	ServerName  string    `json:"server_name"`
	CountryCode string    `json:"country_code"`
	City        string    `json:"city"`
	NodeID      string    `json:"node_id"`
	Protocol    string    `json:"protocol"`
	Interface   Interface `json:"interface"`
	Peer        Peer      `json:"peer"`
	Transport   Transport `json:"transport"`
	Health      Health    `json:"health"`
	IssuedAt    time.Time `json:"issued_at"`
}

// Interface holds the client's tunnel addressing.
type Interface struct {
	Addresses []string `json:"addresses"` // CIDR, e.g. 10.64.0.5/32
	DNS       []string `json:"dns"`
	MTU       int      `json:"mtu"`
}

// Peer describes the server side of the tunnel.
type Peer struct {
	PublicKey           string   `json:"public_key"`
	Endpoint            string   `json:"endpoint"` // host:port
	AllowedIPs          []string `json:"allowed_ips"`
	PersistentKeepalive int      `json:"persistent_keepalive"`
}

// Transport selects how WireGuard packets reach the node.
type Transport struct {
	Type  string `json:"type"`
	VLESS *VLESS `json:"vless,omitempty"`
}

// VLESS parameters for Xray-based obfuscated transports. All values are public.
type VLESS struct {
	Address          string   `json:"address"`
	Port             int      `json:"port"`
	UUID             string   `json:"uuid"`
	Flow             string   `json:"flow,omitempty"`
	Security         string   `json:"security"` // reality | tls
	Network          string   `json:"network"`  // tcp | ws | grpc
	ServerName       string   `json:"server_name"`
	Fingerprint      string   `json:"fingerprint,omitempty"`
	RealityPublicKey string   `json:"reality_public_key,omitempty"`
	RealityShortID   string   `json:"reality_short_id,omitempty"`
	WSPath           string   `json:"ws_path,omitempty"`
	WSHost           string   `json:"ws_host,omitempty"`
	GRPCServiceName  string   `json:"grpc_service_name,omitempty"`
	ALPN             []string `json:"alpn,omitempty"`
	// CACertificatePEM optionally pins a private CA for security=tls.
	CACertificatePEM string `json:"ca_certificate_pem,omitempty"`
}

// Health describes in-tunnel probes the client may use.
type Health struct {
	ProbeIP      string `json:"probe_ip"`       // tunnel gateway (DNS server)
	DNSProbeName string `json:"dns_probe_name"` // name answered by the node resolver
}

// Response is returned by POST /v1/vpn/config.
type Response struct {
	Config    TunnelConfig  `json:"config"`
	Entry     *TunnelConfig `json:"entry,omitempty"` // multi-hop entry (outer) tunnel
	PeerReady bool          `json:"peer_ready"`
}

// ValidateKey checks a base64 Curve25519 public key.
func ValidateKey(k string) error {
	b, err := base64.StdEncoding.DecodeString(k)
	if err != nil || len(b) != 32 || len(k) != 44 {
		return errors.New("must be a base64-encoded 32-byte WireGuard key")
	}
	return nil
}

// Validate checks structural correctness before a tunnel is started.
func (c *TunnelConfig) Validate() error {
	var errs []error
	if len(c.Interface.Addresses) == 0 {
		errs = append(errs, errors.New("interface.addresses is empty"))
	}
	for _, a := range c.Interface.Addresses {
		if _, err := netip.ParsePrefix(a); err != nil {
			errs = append(errs, fmt.Errorf("interface.addresses: %q: %w", a, err))
		}
	}
	for _, d := range c.Interface.DNS {
		if _, err := netip.ParseAddr(d); err != nil {
			errs = append(errs, fmt.Errorf("interface.dns: %q is not an IP address", d))
		}
	}
	if c.Interface.MTU != 0 && (c.Interface.MTU < 1280 || c.Interface.MTU > 1500) {
		errs = append(errs, errors.New("interface.mtu must be within 1280..1500"))
	}
	if err := ValidateKey(c.Peer.PublicKey); err != nil {
		errs = append(errs, fmt.Errorf("peer.public_key: %w", err))
	}
	if _, err := netip.ParseAddrPort(c.Peer.Endpoint); err != nil {
		errs = append(errs, fmt.Errorf("peer.endpoint: %q must be ip:port", c.Peer.Endpoint))
	}
	if len(c.Peer.AllowedIPs) == 0 {
		errs = append(errs, errors.New("peer.allowed_ips is empty"))
	}
	for _, a := range c.Peer.AllowedIPs {
		if _, err := netip.ParsePrefix(a); err != nil {
			errs = append(errs, fmt.Errorf("peer.allowed_ips: %q: %w", a, err))
		}
	}
	switch c.Transport.Type {
	case "", TransportUDP:
	case TransportVLESS:
		v := c.Transport.VLESS
		switch {
		case v == nil:
			errs = append(errs, errors.New("transport.vless is required"))
		case v.Address == "" || v.Port <= 0 || v.Port > 65535:
			errs = append(errs, errors.New("transport.vless address/port invalid"))
		case len(v.UUID) != 36:
			errs = append(errs, errors.New("transport.vless.uuid invalid"))
		case v.Security != "reality" && v.Security != "tls":
			errs = append(errs, errors.New("transport.vless.security must be reality or tls"))
		case v.Network != "tcp" && v.Network != "ws" && v.Network != "grpc":
			errs = append(errs, errors.New("transport.vless.network must be tcp, ws or grpc"))
		case v.Security == "reality" && (v.RealityPublicKey == "" || v.ServerName == ""):
			errs = append(errs, errors.New("reality requires reality_public_key and server_name"))
		}
	default:
		errs = append(errs, fmt.Errorf("transport.type %q unsupported", c.Transport.Type))
	}
	return errors.Join(errs...)
}

// EndpointAddrPort parses the peer endpoint.
func (c *TunnelConfig) EndpointAddrPort() (netip.AddrPort, error) {
	return netip.ParseAddrPort(c.Peer.Endpoint)
}

// Prefixes parses a list of CIDR strings.
func Prefixes(list []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(list))
	for _, s := range list {
		p, err := netip.ParsePrefix(strings.TrimSpace(s))
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Addrs parses a list of IP strings.
func Addrs(list []string) ([]netip.Addr, error) {
	out := make([]netip.Addr, 0, len(list))
	for _, s := range list {
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

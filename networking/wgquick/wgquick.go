// Package wgquick parses standard WireGuard client configuration files (the
// wg-quick / official WireGuard app ".conf" format) so the desktop app can
// connect to any WireGuard server the user operates, without a PATRIK account.
//
// The result separates secrets (private and preshared key) from the public
// tunnel parameters. Error messages never echo key material. Script hooks
// (PreUp/PostUp/PreDown/PostDown) are never executed: they are reported as
// ignored so the user knows they had no effect.
package wgquick

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
)

// MaxSize is the largest configuration file accepted.
const MaxSize = 64 << 10

// Profile is a parsed client configuration.
type Profile struct {
	PrivateKey   wgkeys.Key
	PresharedKey *wgkeys.Key
	// Config holds the public parameters. Peer.Endpoint is "ip:port" when the
	// file used a literal address; otherwise it is empty and EndpointHost /
	// EndpointPort must be resolved before connecting.
	Config       vpnconfig.TunnelConfig
	EndpointHost string
	EndpointPort uint16
	// Ignored lists settings that were present but have no effect here.
	Ignored []string
}

// Endpoint returns the endpoint as written in the file (host:port).
func (p *Profile) Endpoint() string {
	return net.JoinHostPort(p.EndpointHost, strconv.Itoa(int(p.EndpointPort)))
}

// ignoredInterfaceKeys are wg-quick settings that do not apply to the
// PATRIK daemon (it chooses ports and routing itself and never runs hooks).
var ignoredInterfaceKeys = map[string]bool{
	"listenport": true, "fwmark": true, "table": true, "saveconfig": true,
	"preup": true, "postup": true, "predown": true, "postdown": true,
}

// Parse parses a WireGuard client configuration with exactly one [Peer].
func Parse(text string) (*Profile, error) {
	if len(text) > MaxSize {
		return nil, errors.New("configuration file is too large")
	}
	p := &Profile{}
	p.Config.Protocol = vpnconfig.ProtoWireGuard
	p.Config.Transport.Type = vpnconfig.TransportUDP

	section := ""
	peers := 0
	seen := map[string]bool{}
	var haveKey, havePub, haveEndpoint bool
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 0, 4096), MaxSize)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			switch section {
			case "interface":
				if seen["[interface]"] {
					return nil, fmt.Errorf("line %d: duplicate [Interface] section", lineNo)
				}
				seen["[interface]"] = true
			case "peer":
				peers++
				if peers > 1 {
					return nil, fmt.Errorf("line %d: only one [Peer] is supported", lineNo)
				}
			default:
				return nil, fmt.Errorf("line %d: unknown section %q", lineNo, line)
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("line %d: expected \"Key = Value\"", lineNo)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if section == "" {
			return nil, fmt.Errorf("line %d: setting outside of a section", lineNo)
		}
		id := section + "." + key
		// Repeated list keys accumulate (as in wg-quick); scalars must be unique.
		isList := key == "address" || key == "dns" || key == "allowedips"
		if seen[id] && !isList && !ignoredInterfaceKeys[key] {
			return nil, fmt.Errorf("line %d: duplicate %s", lineNo, key)
		}
		seen[id] = true

		switch id {
		case "interface.privatekey":
			k, err := wgkeys.Parse(value)
			if err != nil {
				return nil, fmt.Errorf("line %d: PrivateKey is not a valid WireGuard key", lineNo)
			}
			p.PrivateKey, haveKey = k, true
		case "interface.address":
			for _, item := range splitList(value) {
				pfx, err := parsePrefixOrHost(item)
				if err != nil {
					return nil, fmt.Errorf("line %d: Address %q: %v", lineNo, item, err)
				}
				p.Config.Interface.Addresses = append(p.Config.Interface.Addresses, pfx.String())
			}
		case "interface.dns":
			for _, item := range splitList(value) {
				if a, err := netip.ParseAddr(item); err == nil {
					p.Config.Interface.DNS = append(p.Config.Interface.DNS, a.Unmap().String())
				} else {
					p.Ignored = append(p.Ignored, "DNS search domain "+item)
				}
			}
		case "interface.mtu":
			mtu, err := strconv.Atoi(value)
			if err != nil || mtu < 1280 || mtu > 1500 {
				return nil, fmt.Errorf("line %d: MTU must be a number within 1280..1500", lineNo)
			}
			p.Config.Interface.MTU = mtu
		case "peer.publickey":
			if err := vpnconfig.ValidateKey(value); err != nil {
				return nil, fmt.Errorf("line %d: PublicKey is not a valid WireGuard key", lineNo)
			}
			p.Config.Peer.PublicKey, havePub = value, true
		case "peer.presharedkey":
			k, err := wgkeys.Parse(value)
			if err != nil {
				return nil, fmt.Errorf("line %d: PresharedKey is not a valid WireGuard key", lineNo)
			}
			p.PresharedKey = &k
		case "peer.endpoint":
			host, port, err := splitEndpoint(value)
			if err != nil {
				return nil, fmt.Errorf("line %d: Endpoint %q: %v", lineNo, value, err)
			}
			p.EndpointHost, p.EndpointPort, haveEndpoint = host, port, true
			if a, err := netip.ParseAddr(host); err == nil {
				p.Config.Peer.Endpoint = netip.AddrPortFrom(a.Unmap(), port).String()
			}
		case "peer.allowedips":
			for _, item := range splitList(value) {
				pfx, err := netip.ParsePrefix(item)
				if err != nil {
					return nil, fmt.Errorf("line %d: AllowedIPs %q: %v", lineNo, item, err)
				}
				p.Config.Peer.AllowedIPs = append(p.Config.Peer.AllowedIPs, pfx.Masked().String())
			}
		case "peer.persistentkeepalive":
			if strings.EqualFold(value, "off") {
				p.Config.Peer.PersistentKeepalive = 0
				break
			}
			ka, err := strconv.Atoi(value)
			if err != nil || ka < 0 || ka > 65535 {
				return nil, fmt.Errorf("line %d: PersistentKeepalive must be 0..65535 or off", lineNo)
			}
			p.Config.Peer.PersistentKeepalive = ka
		default:
			if section == "interface" && ignoredInterfaceKeys[key] {
				p.Ignored = append(p.Ignored, canonical(key))
				continue
			}
			return nil, fmt.Errorf("line %d: unsupported setting %q in [%s]", lineNo, key, section)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading configuration: %w", err)
	}
	var missing []string
	if !haveKey {
		missing = append(missing, "[Interface] PrivateKey")
	}
	if len(p.Config.Interface.Addresses) == 0 {
		missing = append(missing, "[Interface] Address")
	}
	if peers == 0 || !havePub {
		missing = append(missing, "[Peer] PublicKey")
	}
	if !haveEndpoint {
		missing = append(missing, "[Peer] Endpoint")
	}
	if len(p.Config.Peer.AllowedIPs) == 0 {
		missing = append(missing, "[Peer] AllowedIPs")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing %s", strings.Join(missing, ", "))
	}
	if p.Config.Peer.PublicKey == p.PrivateKey.Public().String() {
		return nil, errors.New("[Peer] PublicKey is this client's own key; use the server's public key")
	}
	return p, nil
}

// Resolved returns the public tunnel configuration with the endpoint set to
// the given address (the resolved endpoint host).
func (p *Profile) Resolved(addr netip.Addr) vpnconfig.TunnelConfig {
	cfg := p.Config
	cfg.Interface.Addresses = append([]string(nil), p.Config.Interface.Addresses...)
	cfg.Interface.DNS = append([]string(nil), p.Config.Interface.DNS...)
	cfg.Peer.AllowedIPs = append([]string(nil), p.Config.Peer.AllowedIPs...)
	cfg.Peer.Endpoint = netip.AddrPortFrom(addr.Unmap(), p.EndpointPort).String()
	return cfg
}

func splitList(v string) []string {
	var out []string
	for _, item := range strings.Split(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// parsePrefixOrHost accepts "10.0.0.2/32" or a bare address ("10.0.0.2").
func parsePrefixOrHost(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		pfx, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, errors.New("not an address/prefix")
		}
		return netip.PrefixFrom(pfx.Addr().Unmap(), pfx.Bits()), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, errors.New("not an IP address")
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func splitEndpoint(v string) (string, uint16, error) {
	host, portStr, err := net.SplitHostPort(v)
	if err != nil {
		return "", 0, errors.New("must be host:port (IPv6 as [addr]:port)")
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || port == 0 {
		return "", 0, errors.New("invalid port")
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return host, uint16(port), nil
	}
	if !validHostname(host) {
		return "", 0, errors.New("invalid host name")
	}
	return strings.ToLower(strings.TrimSuffix(host, ".")), uint16(port), nil
}

func validHostname(h string) bool {
	h = strings.TrimSuffix(h, ".")
	if h == "" || len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func canonical(key string) string {
	names := map[string]string{"listenport": "ListenPort", "fwmark": "FwMark", "table": "Table", "saveconfig": "SaveConfig",
		"preup": "PreUp", "postup": "PostUp", "predown": "PreDown", "postdown": "PostDown"}
	if n, ok := names[key]; ok {
		return n
	}
	return key
}

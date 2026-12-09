// Package xray builds Xray-core configurations that carry WireGuard UDP inside
// VLESS streams (REALITY, TLS, WebSocket or gRPC), and manages the xray
// process. The server side only ever forwards to the node's local WireGuard
// port, so a leaked VLESS id cannot turn the node into an open proxy.
package xray

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"golang.org/x/crypto/curve25519"

	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
)

// LogLevel is xray's log level ("warning" in production; tests may raise it).
// Access logs are always disabled so no destinations are recorded.
var LogLevel = "warning"

// ClientConfig renders the client configuration: a local UDP "tunnel"
// (dokodemo-door) inbound on 127.0.0.1:localPort whose traffic is carried by a
// VLESS outbound to the node and delivered to wgTarget ("127.0.0.1:51820").
func ClientConfig(v *vpnconfig.VLESS, localPort int, wgTarget string) ([]byte, error) {
	host, port, err := splitHostPort(wgTarget)
	if err != nil {
		return nil, err
	}
	stream, err := streamSettings(v)
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{
		"log": map[string]any{"loglevel": LogLevel, "access": "none", "dnsLog": false},
		"inbounds": []any{map[string]any{
			"tag": "wg-in", "listen": "127.0.0.1", "port": localPort, "protocol": "dokodemo-door",
			"settings": map[string]any{"address": host, "port": port, "network": "udp"},
		}},
		"outbounds": []any{map[string]any{
			"tag": "proxy", "protocol": "vless",
			"settings": map[string]any{"vnext": []any{map[string]any{
				"address": v.Address, "port": v.Port,
				"users": []any{map[string]any{"id": v.UUID, "encryption": "none", "flow": v.Flow}},
			}}},
			"streamSettings": stream,
		}},
	}
	return json.MarshalIndent(cfg, "", "  ")
}

func streamSettings(v *vpnconfig.VLESS) (map[string]any, error) {
	s := map[string]any{"network": v.Network, "security": v.Security}
	switch v.Security {
	case "reality":
		s["realitySettings"] = map[string]any{"serverName": v.ServerName, "fingerprint": orDefault(v.Fingerprint, "chrome"),
			"publicKey": v.RealityPublicKey, "shortId": v.RealityShortID}
	case "tls":
		tls := map[string]any{"serverName": v.ServerName, "fingerprint": orDefault(v.Fingerprint, "chrome")}
		if len(v.ALPN) > 0 {
			tls["alpn"] = v.ALPN
		}
		if v.CACertificatePEM != "" {
			tls["certificates"] = []any{map[string]any{"usage": "verify", "certificate": pemLines(v.CACertificatePEM)}}
		}
		s["tlsSettings"] = tls
	default:
		return nil, fmt.Errorf("xray: unsupported security %q", v.Security)
	}
	switch v.Network {
	case "tcp":
	case "ws":
		s["wsSettings"] = map[string]any{"path": orDefault(v.WSPath, "/"), "host": v.WSHost}
	case "grpc":
		s["grpcSettings"] = map[string]any{"serviceName": v.GRPCServiceName}
	default:
		return nil, fmt.Errorf("xray: unsupported network %q", v.Network)
	}
	return s, nil
}

// ServerOptions describe a node-side VLESS inbound.
type ServerOptions struct {
	Listen   string // "0.0.0.0"
	Port     int
	UUID     string
	Security string // reality | tls
	Network  string // tcp | ws | grpc
	WGPort   int    // local WireGuard UDP port
	// REALITY
	RealityPrivateKey string
	RealityDest       string // e.g. "www.example.com:443" (a real TLS site the operator chose)
	ServerNames       []string
	ShortIDs          []string
	// TLS
	CertFile, KeyFile string
	ALPN              []string
	WSPath            string
	GRPCServiceName   string
}

// ServerConfig renders the node-side configuration.
func ServerConfig(o ServerOptions) ([]byte, error) {
	stream := map[string]any{"network": o.Network, "security": o.Security}
	switch o.Security {
	case "reality":
		if o.RealityPrivateKey == "" || o.RealityDest == "" || len(o.ServerNames) == 0 {
			return nil, fmt.Errorf("xray: reality requires private key, dest and server names")
		}
		stream["realitySettings"] = map[string]any{"show": false, "dest": o.RealityDest, "serverNames": o.ServerNames,
			"privateKey": o.RealityPrivateKey, "shortIds": o.ShortIDs}
	case "tls":
		if o.CertFile == "" || o.KeyFile == "" {
			return nil, fmt.Errorf("xray: tls requires certificate and key files")
		}
		tls := map[string]any{"certificates": []any{map[string]any{"certificateFile": o.CertFile, "keyFile": o.KeyFile}}}
		if len(o.ALPN) > 0 {
			tls["alpn"] = o.ALPN
		}
		stream["tlsSettings"] = tls
	default:
		return nil, fmt.Errorf("xray: unsupported security %q", o.Security)
	}
	switch o.Network {
	case "tcp":
	case "ws":
		stream["wsSettings"] = map[string]any{"path": orDefault(o.WSPath, "/")}
	case "grpc":
		stream["grpcSettings"] = map[string]any{"serviceName": o.GRPCServiceName}
	default:
		return nil, fmt.Errorf("xray: unsupported network %q", o.Network)
	}
	cfg := map[string]any{
		"log": map[string]any{"loglevel": LogLevel, "access": "none", "dnsLog": false},
		"inbounds": []any{map[string]any{
			"tag": "vless-in", "listen": orDefault(o.Listen, "0.0.0.0"), "port": o.Port, "protocol": "vless",
			"settings":       map[string]any{"clients": []any{map[string]any{"id": o.UUID}}, "decryption": "none"},
			"streamSettings": stream,
		}},
		"outbounds": []any{
			// Xray >= 26.10.21 blocks private/loopback targets in freedom by
			// default; allow exactly the local WireGuard port and nothing else.
			map[string]any{"tag": "wireguard", "protocol": "freedom", "settings": map[string]any{
				"finalRules": []any{map[string]any{"action": "allow", "network": "udp", "ip": []string{"127.0.0.1/32"}, "port": fmt.Sprint(o.WGPort)}},
			}},
			map[string]any{"tag": "block", "protocol": "blackhole"},
		},
		"routing": map[string]any{"domainStrategy": "AsIs", "rules": []any{
			map[string]any{"type": "field", "inboundTag": []string{"vless-in"}, "ip": []string{"127.0.0.1"},
				"port": fmt.Sprint(o.WGPort), "network": "udp", "outboundTag": "wireguard"},
			map[string]any{"type": "field", "inboundTag": []string{"vless-in"}, "outboundTag": "block"},
		}},
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// RealityKeyPair generates an X25519 key pair in Xray's base64url encoding.
func RealityKeyPair() (private, public string, err error) {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return "", "", err
	}
	k[0] &= 248
	k[31] = (k[31] & 127) | 64
	pub, err := curve25519.X25519(k, curve25519.Basepoint)
	if err != nil {
		return "", "", err
	}
	return base64.RawURLEncoding.EncodeToString(k), base64.RawURLEncoding.EncodeToString(pub), nil
}

// ShortID returns a random REALITY short id (8 bytes hex).
func ShortID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func pemLines(pem string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(pem), "\n") {
		out = append(out, strings.TrimRight(l, "\r"))
	}
	return out
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func splitHostPort(s string) (string, int, error) {
	i := strings.LastIndex(s, ":")
	if i <= 0 {
		return "", 0, fmt.Errorf("xray: invalid host:port %q", s)
	}
	var port int
	if _, err := fmt.Sscanf(s[i+1:], "%d", &port); err != nil || port <= 0 || port > 65535 {
		return "", 0, fmt.Errorf("xray: invalid port in %q", s)
	}
	return strings.Trim(s[:i], "[]"), port, nil
}

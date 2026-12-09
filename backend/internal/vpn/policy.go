package vpn

// PrivacyMode is a named, documented preset of concrete client settings.
// Clients apply exactly these settings; the labels promise nothing beyond them.
type PrivacyMode struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Settings    PrivacySettings `json:"settings"`
}

// PrivacySettings are the enforceable knobs of a privacy mode.
type PrivacySettings struct {
	KillSwitch          bool   `json:"kill_switch"`
	AllowLAN            bool   `json:"allow_lan"`
	DNSMode             string `json:"dns_mode"` // tunnel | tunnel_strict
	BlockIPv6Leaks      bool   `json:"block_ipv6_leaks"`
	AutoReconnect       bool   `json:"auto_reconnect"`
	PreferObfuscation   bool   `json:"prefer_obfuscation"`
	Multihop            bool   `json:"multihop"`
	KeyRotationHours    int    `json:"key_rotation_hours"`
	ConnectionHistory   bool   `json:"connection_history"`
	ConnectOnUntrusted  bool   `json:"connect_on_untrusted_networks"`
	RandomizeLocalPorts bool   `json:"randomize_local_ports"`
}

// PrivacyModes are served to every client so all platforms share one definition.
var PrivacyModes = []PrivacyMode{
	{
		ID: "standard", Name: "Standard Privacy",
		Description: "WireGuard tunnel for all traffic, DNS through the tunnel resolver, IPv6 leak blocking, automatic reconnection. Kill switch off; LAN access allowed.",
		Settings: PrivacySettings{KillSwitch: false, AllowLAN: true, DNSMode: "tunnel", BlockIPv6Leaks: true, AutoReconnect: true,
			KeyRotationHours: 24 * 30, RandomizeLocalPorts: true},
	},
	{
		ID: "enhanced", Name: "Enhanced Privacy",
		Description: "Standard plus kill switch, DNS restricted to the tunnel resolver (other DNS blocked where the platform supports it), weekly device-key rotation and no connection history.",
		Settings: PrivacySettings{KillSwitch: true, AllowLAN: true, DNSMode: "tunnel_strict", BlockIPv6Leaks: true, AutoReconnect: true,
			KeyRotationHours: 24 * 7, ConnectOnUntrusted: true, RandomizeLocalPorts: true},
	},
	{
		ID: "maximum", Name: "Maximum Tunnel Protection",
		Description: "Enhanced plus LAN access blocked, multi-hop (two nested WireGuard tunnels) where the plan allows, obfuscated VLESS transport preferred where available, and daily key rotation.",
		Settings: PrivacySettings{KillSwitch: true, AllowLAN: false, DNSMode: "tunnel_strict", BlockIPv6Leaks: true, AutoReconnect: true,
			PreferObfuscation: true, Multihop: true, KeyRotationHours: 24, ConnectOnUntrusted: true, RandomizeLocalPorts: true},
	},
}

// RoutingPolicy is returned by GET /v1/vpn/routing-policy.
type RoutingPolicy struct {
	DefaultAllowedIPs []string      `json:"default_allowed_ips"`
	LANRanges         []string      `json:"lan_ranges"`
	NeverTunnel       []string      `json:"never_tunnel"`
	PrivacyModes      []PrivacyMode `json:"privacy_modes"`
	SplitTunnel       SplitTunnel   `json:"split_tunnel"`
	DefaultMTU        int           `json:"default_mtu"`
}

// SplitTunnel documents what each platform supports.
type SplitTunnel struct {
	CIDRMaxEntries int                 `json:"cidr_max_entries"`
	AppBased       map[string]bool     `json:"app_based"`
	Notes          map[string]string   `json:"notes"`
}

// Policy returns the routing policy.
func Policy() RoutingPolicy {
	return RoutingPolicy{
		DefaultAllowedIPs: []string{"0.0.0.0/0", "::/0"},
		LANRanges:         []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "fe80::/10", "fc00::/7"},
		NeverTunnel:       []string{"224.0.0.0/4", "255.255.255.255/32", "ff00::/8"},
		PrivacyModes:      PrivacyModes,
		DefaultMTU:        1380,
		SplitTunnel: SplitTunnel{
			CIDRMaxEntries: 256,
			AppBased:       map[string]bool{"android": true, "windows": false, "macos": false, "linux": false},
			Notes: map[string]string{
				"android": "Per-app include/exclude via VpnService allowed/disallowed applications.",
				"windows": "Address-based (CIDR) split tunneling only; per-app routing requires a WFP callout driver (not shipped).",
				"macos":   "Address-based (CIDR) split tunneling only.",
				"linux":   "Address-based (CIDR) split tunneling only; cgroup-based per-app routing is planned.",
			},
		},
	}
}

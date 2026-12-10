// Package engine is the unified connection engine used by the desktop daemon.
// Callers never deal with protocol details: they pass candidate configurations
// and settings, and observe states. The engine only reports Connected after
// the WireGuard handshake completed AND a DNS query through the tunnel
// succeeded.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/patrikvpn/patrik-vpn/networking/cidr"
	"github.com/patrikvpn/patrik-vpn/networking/platform"
	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
)

// State of the engine.
type State string

// States.
const (
	StateDisconnected  State = "disconnected"
	StateConnecting    State = "connecting"
	StateConnected     State = "connected"
	StateReconnecting  State = "reconnecting"
	StateDisconnecting State = "disconnecting"
	StateError         State = "error"
)

// SplitTunnel configures address-based split tunneling.
type SplitTunnel struct {
	Mode  string   `json:"mode"` // off | exclude | include
	CIDRs []string `json:"cidrs"`
}

// Settings control the connection behaviour.
type Settings struct {
	KillSwitch       bool          `json:"kill_switch"`
	AllowLAN         bool          `json:"allow_lan"`
	DNSMode          string        `json:"dns_mode"` // tunnel | tunnel_strict
	BlockIPv6Leaks   bool          `json:"block_ipv6_leaks"`
	AutoReconnect    bool          `json:"auto_reconnect"`
	SplitTunnel      SplitTunnel   `json:"split_tunnel"`
	MTU              int           `json:"mtu"`
	HandshakeTimeout time.Duration `json:"-"`
}

// Candidate is one way to connect: a single tunnel, or a multi-hop pair.
type Candidate struct {
	Config vpnconfig.TunnelConfig  `json:"config"`
	Entry  *vpnconfig.TunnelConfig `json:"entry,omitempty"`
}

// ConnectRequest starts a connection.
type ConnectRequest struct {
	Candidates []Candidate `json:"candidates"`
	Settings   Settings    `json:"settings"`
}

// ErrorInfo is a user-presentable error.
type ErrorInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Hop describes an active tunnel hop.
type Hop struct {
	Role        string `json:"role"` // single | entry | exit
	ServerID    string `json:"server_id"`
	ServerName  string `json:"server_name"`
	CountryCode string `json:"country_code"`
	Protocol    string `json:"protocol"`
	Transport   string `json:"transport"`
}

// Status is a snapshot of the engine.
type Status struct {
	State            State      `json:"state"`
	Since            time.Time  `json:"since"`
	Hops             []Hop      `json:"hops"`
	Multihop         bool       `json:"multihop"`
	Addresses        []string   `json:"addresses"`
	DNS              []string   `json:"dns"`
	KillSwitchActive bool       `json:"kill_switch_active"`
	LastHandshake    *time.Time `json:"last_handshake,omitempty"`
	ReconnectAttempt int        `json:"reconnect_attempt"`
	Error            *ErrorInfo `json:"error,omitempty"`
	ConfigID         string     `json:"config_id,omitempty"`
}

// Stats are local counters read from the WireGuard device.
type Stats struct {
	RxBytes         uint64     `json:"rx_bytes"`
	TxBytes         uint64     `json:"tx_bytes"`
	RxRate          float64    `json:"rx_bytes_per_sec"`
	TxRate          float64    `json:"tx_bytes_per_sec"`
	SessionSeconds  float64    `json:"session_seconds"`
	LastHandshake   *time.Time `json:"last_handshake,omitempty"`
	HandshakeAgeSec *float64   `json:"handshake_age_seconds,omitempty"`
	Source          string     `json:"source"`
}

// Options configure the engine.
type Options struct {
	Platform   platform.Platform
	PrivateKey func() (wgkeys.Key, error)
	// PresharedKey optionally returns the WireGuard preshared key of the
	// exit tunnel (imported profiles); nil means none.
	PresharedKey    func() *wgkeys.Key
	XrayBinary      string
	Logger          *slog.Logger
	TunnelName      string
	MonitorInterval time.Duration
	HealthInterval  time.Duration
	MaxBackoff      time.Duration
	MaxAttempts     int // failover attempts before giving up (0 = 3 per candidate)
	Now             func() time.Time
}

// Engine is safe for concurrent use.
type Engine struct {
	opts Options
	log  *slog.Logger

	mu       sync.Mutex
	status   Status
	sess     *session
	req      *ConnectRequest
	cancelMo context.CancelFunc
	subs     map[chan Status]struct{}
	opMu     sync.Mutex // serializes connect/disconnect operations

	statsMu   sync.Mutex
	lastStats Stats
	lastRx    uint64
	lastTx    uint64
	lastAt    time.Time
}

// New creates an engine.
func New(opts Options) *Engine {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.TunnelName == "" {
		opts.TunnelName = "PatrikVPN"
	}
	if opts.MonitorInterval == 0 {
		opts.MonitorInterval = 5 * time.Second
	}
	if opts.HealthInterval == 0 {
		opts.HealthInterval = 30 * time.Second
	}
	if opts.MaxBackoff == 0 {
		opts.MaxBackoff = 30 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	e := &Engine{opts: opts, log: opts.Logger, subs: map[chan Status]struct{}{}}
	e.status = Status{State: StateDisconnected, Since: opts.Now()}
	return e
}

// Status returns the current status.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.status
	s.KillSwitchActive = e.opts.Platform.Firewall().Active()
	return s
}

// Subscribe returns a channel receiving status changes (latest wins).
func (e *Engine) Subscribe() (<-chan Status, func()) {
	ch := make(chan Status, 1)
	e.mu.Lock()
	e.subs[ch] = struct{}{}
	e.mu.Unlock()
	return ch, func() {
		e.mu.Lock()
		delete(e.subs, ch)
		e.mu.Unlock()
	}
}

func (e *Engine) setState(st State, mutate func(*Status)) {
	e.mu.Lock()
	if e.status.State != st {
		e.status.Since = e.opts.Now()
	}
	e.status.State = st
	if mutate != nil {
		mutate(&e.status)
	}
	snap := e.status
	snap.KillSwitchActive = e.opts.Platform.Firewall().Active()
	subs := make([]chan Status, 0, len(e.subs))
	for ch := range e.subs {
		subs = append(subs, ch)
	}
	e.mu.Unlock()
	e.log.Info("vpn state", "state", st)
	for _, ch := range subs {
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- snap:
		default:
		}
	}
}

// ConnectError carries a machine-readable code.
type ConnectError struct {
	Code string
	Err  error
}

func (c *ConnectError) Error() string { return c.Code + ": " + c.Err.Error() }
func (c *ConnectError) Unwrap() error { return c.Err }

func codeOf(err error) string {
	var ce *ConnectError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return "connect_failed"
}

// ValidateConfiguration checks a request before anything is changed.
func ValidateConfiguration(req ConnectRequest, caps platform.Capabilities) error {
	if len(req.Candidates) == 0 {
		return &ConnectError{Code: "invalid_configuration", Err: errors.New("no server configuration supplied")}
	}
	for i, c := range req.Candidates {
		if err := c.Config.Validate(); err != nil {
			return &ConnectError{Code: "invalid_configuration", Err: fmt.Errorf("candidate %d: %w", i, err)}
		}
		if c.Entry != nil {
			if err := c.Entry.Validate(); err != nil {
				return &ConnectError{Code: "invalid_configuration", Err: fmt.Errorf("candidate %d entry: %w", i, err)}
			}
		}
	}
	s := req.Settings
	switch s.SplitTunnel.Mode {
	case "", "off":
	case "exclude", "include":
		if len(s.SplitTunnel.CIDRs) > 256 {
			return &ConnectError{Code: "invalid_configuration", Err: errors.New("at most 256 split-tunnel entries")}
		}
		if _, err := vpnconfig.Prefixes(s.SplitTunnel.CIDRs); err != nil {
			return &ConnectError{Code: "invalid_configuration", Err: fmt.Errorf("split tunnel: %w", err)}
		}
		if s.SplitTunnel.Mode == "include" && len(s.SplitTunnel.CIDRs) == 0 {
			return &ConnectError{Code: "invalid_configuration", Err: errors.New("include mode needs at least one network")}
		}
	default:
		return &ConnectError{Code: "invalid_configuration", Err: fmt.Errorf("unknown split tunnel mode %q", s.SplitTunnel.Mode)}
	}
	if (s.KillSwitch && !caps.KillSwitch) || (s.DNSMode == "tunnel_strict" && !caps.StrictDNS) {
		return &ConnectError{Code: "unsupported_feature", Err: errors.New("the kill switch / strict DNS is not available on this platform")}
	}
	if s.MTU != 0 && (s.MTU < 1280 || s.MTU > 1500) {
		return &ConnectError{Code: "invalid_configuration", Err: errors.New("mtu must be within 1280..1500")}
	}
	return nil
}

// Routes computes the prefixes routed into the tunnel for cfg and settings.
func Routes(cfg vpnconfig.TunnelConfig, s Settings) ([]netip.Prefix, error) {
	allowed, err := vpnconfig.Prefixes(cfg.Peer.AllowedIPs)
	if err != nil {
		return nil, err
	}
	hasV6 := false
	for _, a := range cfg.Interface.Addresses {
		if p, err := netip.ParsePrefix(a); err == nil && p.Addr().Is6() {
			hasV6 = true
		}
	}
	include := allowed
	switch s.SplitTunnel.Mode {
	case "include":
		include, _ = vpnconfig.Prefixes(s.SplitTunnel.CIDRs)
	}
	var exclude []netip.Prefix
	exclude = append(exclude, cidr.Multicast()...)
	if s.AllowLAN {
		exclude = append(exclude, cidr.LAN()...)
	}
	if s.SplitTunnel.Mode == "exclude" {
		ex, _ := vpnconfig.Prefixes(s.SplitTunnel.CIDRs)
		exclude = append(exclude, ex...)
	}
	routes := cidr.Subtract(include, exclude)
	// IPv6 leak protection: without IPv6 inside the tunnel, still route ::/0
	// into it so IPv6 traffic is dropped by the tunnel instead of leaking.
	if !hasV6 && s.BlockIPv6Leaks && s.SplitTunnel.Mode != "include" {
		v6 := netip.MustParsePrefix("::/0")
		found := false
		for _, r := range routes {
			if r.Addr().Is6() {
				found = true
			}
		}
		if !found {
			routes = append(routes, cidr.Subtract([]netip.Prefix{v6}, exclude)...)
		}
	}
	// The tunnel resolver and health-probe address always go through the
	// tunnel, whatever the split-tunnel mode: tunnel subnets live in private
	// ranges (e.g. 10.64.0.0/24), which "allow LAN" or an exclude list would
	// otherwise route to the physical network (a DNS leak and a failed probe).
	routes = append(routes, tunnelServiceHosts(cfg)...)
	return cidr.Normalize(routes), nil
}

// tunnelServiceHosts returns host prefixes for the in-tunnel DNS servers and
// the health-probe address of cfg.
func tunnelServiceHosts(cfg vpnconfig.TunnelConfig) []netip.Prefix {
	var hosts []netip.Prefix
	addrs := append([]string{}, cfg.Interface.DNS...)
	if cfg.Health.ProbeIP != "" {
		addrs = append(addrs, cfg.Health.ProbeIP)
	}
	for _, d := range addrs {
		if a, err := netip.ParseAddr(d); err == nil {
			hosts = append(hosts, cidr.HostPrefix(a.Unmap()))
		}
	}
	return hosts
}

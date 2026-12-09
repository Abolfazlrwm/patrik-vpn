package nodeagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
)

// Version of the agent.
var Version = "0.1.0"

// ProtocolOffer is an obfuscated transport this node serves (public params).
type ProtocolOffer struct {
	ID     string         `json:"id"`
	Port   int            `json:"port"`
	Params map[string]any `json:"params"`
}

// Config configures the agent.
type Config struct {
	APIBaseURL      string
	StateDir        string
	EnrollmentToken string
	WGPort          int
	PingPort        int // 0 disables the TCP ping listener
	PingListen      string
	DNSUpstreams    []string
	Protocols       []ProtocolOffer
	HeartbeatEvery  time.Duration
	FullSyncEvery   time.Duration
	HTTPClient      *http.Client
	Logger          *slog.Logger
	// NewBackend builds the data plane once the node identity is known.
	NewBackend func(st *State) (Backend, error)
}

// State is persisted in StateDir/state.json (mode 0600).
type State struct {
	NodeID         string  `json:"node_id"`
	Credential     string  `json:"credential"`
	PrivateKey     string  `json:"wg_private_key"`
	TunnelIPv4CIDR string  `json:"tunnel_ipv4_cidr"`
	TunnelIPv6CIDR *string `json:"tunnel_ipv6_cidr"`
	WGPort         int     `json:"wg_port"`
	RelayPort      int     `json:"relay_port"`
}

// Gateways returns the tunnel gateway addresses (first host of each subnet).
func (s *State) Gateways() ([]netip.Addr, error) {
	var out []netip.Addr
	p4, err := netip.ParsePrefix(s.TunnelIPv4CIDR)
	if err != nil {
		return nil, err
	}
	out = append(out, p4.Masked().Addr().Next())
	if s.TunnelIPv6CIDR != nil {
		p6, err := netip.ParsePrefix(*s.TunnelIPv6CIDR)
		if err != nil {
			return nil, err
		}
		out = append(out, p6.Masked().Addr().Next())
	}
	return out, nil
}

// Agent is a running node agent.
type Agent struct {
	cfg     Config
	log     *slog.Logger
	state   *State
	backend Backend
	relays  *relayManager
	dns     *dnsService

	mu      sync.Mutex
	applied int64
}

// New validates cfg.
func New(cfg Config) (*Agent, error) {
	if cfg.APIBaseURL == "" || cfg.StateDir == "" || cfg.NewBackend == nil {
		return nil, errors.New("nodeagent: APIBaseURL, StateDir and NewBackend are required")
	}
	if cfg.HeartbeatEvery == 0 {
		cfg.HeartbeatEvery = 15 * time.Second
	}
	if cfg.FullSyncEvery == 0 {
		cfg.FullSyncEvery = 10 * time.Minute
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 45 * time.Second}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if len(cfg.DNSUpstreams) == 0 {
		cfg.DNSUpstreams = []string{"https://1.1.1.1/dns-query", "https://9.9.9.9/dns-query"}
	}
	return &Agent{cfg: cfg, log: cfg.Logger}, nil
}

func (a *Agent) statePath() string { return filepath.Join(a.cfg.StateDir, "state.json") }

func (a *Agent) loadState() (*State, error) {
	b, err := os.ReadFile(a.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("nodeagent: corrupt state file: %w", err)
	}
	return &s, nil
}

func (a *Agent) saveState(s *State) error {
	if err := os.MkdirAll(a.cfg.StateDir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := a.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.statePath())
}

// Start enrolls if needed and starts the data plane and services. It returns
// after the first peer sync so callers know the node is ready.
func (a *Agent) Start(ctx context.Context) error {
	st, err := a.loadState()
	if err != nil {
		return err
	}
	if st == nil || st.Credential == "" {
		if st, err = a.enroll(ctx); err != nil {
			return err
		}
	}
	a.state = st
	if a.backend, err = a.cfg.NewBackend(st); err != nil {
		return fmt.Errorf("nodeagent: data plane: %w", err)
	}
	gws, err := st.Gateways()
	if err != nil {
		return err
	}
	if a.dns, err = startDNS(a.backend, gws, a.cfg.DNSUpstreams); err != nil {
		return fmt.Errorf("nodeagent: dns: %w", err)
	}
	a.relays = newRelayManager(a.backend, gws[0], a.log)
	if a.cfg.PingPort > 0 {
		if err := startPing(ctx, a.cfg.PingListen, a.cfg.PingPort, a.log); err != nil {
			return fmt.Errorf("nodeagent: ping listener: %w", err)
		}
	}
	if err := a.syncOnce(ctx, 0, 0); err != nil {
		return err
	}
	return nil
}

// Run keeps peers in sync and sends heartbeats until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	go a.heartbeatLoop(ctx)
	backoff := time.Second
	lastFull := time.Now()
	for ctx.Err() == nil {
		since := a.appliedVersion()
		if time.Since(lastFull) > a.cfg.FullSyncEvery {
			since, lastFull = 0, time.Now()
		}
		if err := a.syncOnce(ctx, since, 25); err != nil {
			if ctx.Err() != nil {
				break
			}
			a.log.Warn("peer sync failed", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, time.Minute)
			continue
		}
		backoff = time.Second
	}
	a.shutdown()
}

func (a *Agent) shutdown() {
	if a.relays != nil {
		a.relays.closeAll()
	}
	if a.dns != nil {
		a.dns.close()
	}
	if a.backend != nil {
		_ = a.backend.Close()
	}
}

// Backend returns the data plane (tests use it to host in-tunnel services).
func (a *Agent) Backend() Backend { return a.backend }

// State returns the node identity.
func (a *Agent) State() *State { return a.state }

func (a *Agent) appliedVersion() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.applied
}

func (a *Agent) enroll(ctx context.Context) (*State, error) {
	if a.cfg.EnrollmentToken == "" {
		return nil, errors.New("nodeagent: not enrolled and no enrollment token supplied")
	}
	key, err := wgkeys.GeneratePrivate()
	if err != nil {
		return nil, err
	}
	body := map[string]any{"enrollment_token": a.cfg.EnrollmentToken, "wg_public_key": key.Public().String(),
		"agent_version": Version, "protocols": a.cfg.Protocols}
	if a.cfg.PingPort > 0 {
		body["ping_port"] = a.cfg.PingPort
	}
	var resp struct {
		NodeID         string  `json:"node_id"`
		Credential     string  `json:"credential"`
		TunnelIPv4CIDR string  `json:"tunnel_ipv4_cidr"`
		TunnelIPv6CIDR *string `json:"tunnel_ipv6_cidr"`
		WGPort         int     `json:"wg_port"`
		RelayPort      int     `json:"relay_port"`
	}
	if _, err := a.call(ctx, http.MethodPost, "/v1/node/enroll", "", body, &resp); err != nil {
		return nil, fmt.Errorf("nodeagent: enroll: %w", err)
	}
	st := &State{NodeID: resp.NodeID, Credential: resp.Credential, PrivateKey: key.String(), TunnelIPv4CIDR: resp.TunnelIPv4CIDR,
		TunnelIPv6CIDR: resp.TunnelIPv6CIDR, WGPort: resp.WGPort, RelayPort: resp.RelayPort}
	if err := a.saveState(st); err != nil {
		return nil, err
	}
	a.log.Info("node enrolled", "node_id", st.NodeID)
	return st, nil
}

type peerSet struct {
	Version int64   `json:"version"`
	Peers   []Peer  `json:"peers"`
	Relays  []Relay `json:"relays"`
}

func (a *Agent) syncOnce(ctx context.Context, since int64, wait int) error {
	var set peerSet
	status, err := a.call(ctx, http.MethodGet, fmt.Sprintf("/v1/node/peers?since=%d&wait=%d", since, wait), a.state.Credential, nil, &set)
	if err != nil {
		return err
	}
	if status == http.StatusNoContent {
		return nil
	}
	if err := a.backend.Apply(set.Peers); err != nil {
		return fmt.Errorf("apply peers: %w", err)
	}
	a.relays.apply(set.Relays)
	a.mu.Lock()
	a.applied = set.Version
	a.mu.Unlock()
	a.log.Info("peer set applied", "version", set.Version, "peers", len(set.Peers), "relays", len(set.Relays))
	return nil
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	t := time.NewTicker(a.cfg.HeartbeatEvery)
	defer t.Stop()
	cpu := newCPUSampler()
	for {
		if err := a.Heartbeat(ctx, cpu); err != nil && ctx.Err() == nil {
			a.log.Warn("heartbeat failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Heartbeat sends one heartbeat.
func (a *Agent) Heartbeat(ctx context.Context, cpu *cpuSampler) error {
	stats, err := a.backend.Stats()
	if err != nil {
		return err
	}
	cpuPct, memPct := 0.0, 0.0
	if cpu != nil {
		cpuPct = cpu.sample()
		memPct = memoryPercent()
	}
	body := map[string]any{"agent_version": Version, "load_percent": cpuPct, "cpu_percent": cpuPct, "mem_percent": memPct, "peers": stats}
	_, err = a.call(ctx, http.MethodPost, "/v1/node/heartbeat", a.state.Credential, body, nil)
	return err
}

func (a *Agent) call(ctx context.Context, method, path, cred string, body, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.cfg.APIBaseURL, "/")+path, rd)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cred != "" {
		req.Header.Set("Authorization", "Node "+cred)
	}
	req.Header.Set("User-Agent", "patrik-node-agent/"+Version)
	resp, err := a.cfg.HTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && resp.StatusCode != http.StatusNoContent && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

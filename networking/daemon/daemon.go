package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/patrikvpn/patrik-vpn/networking/engine"
	"github.com/patrikvpn/patrik-vpn/networking/platform"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/xray"
)

// Version of the daemon.
var Version = "0.1.0"

// Settings persisted by the daemon.
type Settings struct {
	AutoConnect bool `json:"auto_connect"`
	// AlwaysRequireVPN keeps the kill switch engaged even while disconnected.
	AlwaysRequireVPN bool `json:"always_require_vpn"`
}

// state is written while connected so an unclean exit can be detected.
type state struct {
	Active      bool                   `json:"active"`
	KillSwitch  bool                   `json:"kill_switch"`
	LastRequest *engine.ConnectRequest `json:"last_request,omitempty"`
	// LastProfileID is set when the last connection used an imported profile.
	LastProfileID string   `json:"last_profile_id,omitempty"`
	Settings      Settings `json:"settings"`
}

// Daemon wires the engine, key store and persistent state.
type Daemon struct {
	Dir      string
	Platform platform.Platform
	Engine   *engine.Engine
	Keys     *KeyStore
	Profiles *ProfileStore
	// Resolve looks up profile endpoint host names (system resolver by default).
	Resolve func(context.Context, string) ([]netip.Addr, error)
	Log     *slog.Logger
	Token   string
	XrayBin string

	mu sync.Mutex
	st state
	// recovered is set when the previous run ended while connected.
	recovered bool

	keyMu sync.Mutex
	// active holds the keys of the imported profile in use (nil = device key).
	active *activeProfile
}

// New prepares a daemon rooted at dir.
func New(dir string, p platform.Platform, log *slog.Logger, xrayBin string) (*Daemon, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	d := &Daemon{Dir: dir, Platform: p, Log: log, Keys: NewKeyStore(dir), Profiles: NewProfileStore(dir), Resolve: systemResolve, XrayBin: xrayBin}
	d.Engine = engine.New(engine.Options{Platform: p, PrivateKey: d.privateKey, PresharedKey: d.presharedKey, XrayBinary: xrayBin, Logger: log})
	if err := d.loadState(); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Daemon) statePath() string { return filepath.Join(d.Dir, "state.json") }

func (d *Daemon) loadState() error {
	b, err := os.ReadFile(d.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &d.st); err != nil {
		d.Log.Warn("ignoring corrupt daemon state", "err", err)
		d.st = state{}
	}
	return nil
}

func (d *Daemon) saveState() {
	b, _ := json.MarshalIndent(d.st, "", "  ")
	tmp := d.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		d.Log.Error("save state", "err", err)
		return
	}
	_ = restrictToService(tmp)
	if err := os.Rename(tmp, d.statePath()); err != nil {
		d.Log.Error("save state", "err", err)
	}
}

// WriteToken creates the per-boot IPC token readable by local users.
func (d *Daemon) WriteToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	d.Token = hex.EncodeToString(b)
	path := filepath.Join(d.Dir, "ipc-token")
	if err := os.WriteFile(path, []byte(d.Token), 0o644); err != nil {
		return "", err
	}
	return path, allowLocalUsersRead(path)
}

// Recover runs at startup: after an unclean exit with the kill switch on, the
// firewall is re-engaged (fail closed) until the user decides; with
// auto-connect the last connection is re-established.
func (d *Daemon) Recover(ctx context.Context) {
	d.mu.Lock()
	st := d.st
	d.mu.Unlock()
	// Routes, rules and DNS changes of a session that died with the previous
	// process are removed first; the firewall decision follows below.
	d.cleanupLeftovers()
	if st.Active && st.KillSwitch && st.LastRequest != nil {
		d.recovered = true
		d.Log.Warn("previous session ended unexpectedly; keeping traffic blocked")
		if err := d.applyBlock(st.LastRequest); err != nil {
			d.Log.Error("re-engaging kill switch failed", "err", err)
		}
	} else if st.Settings.AlwaysRequireVPN && st.LastRequest != nil {
		if err := d.applyBlock(st.LastRequest); err != nil {
			d.Log.Error("always-require-VPN block failed", "err", err)
		}
	}
	if st.LastRequest == nil {
		return
	}
	if st.Settings.AutoConnect || (d.recovered && st.LastRequest.Settings.AutoReconnect) {
		go func() {
			var err error
			if st.LastProfileID != "" {
				err = d.ConnectProfile(ctx, st.LastProfileID, st.LastRequest.Settings)
			} else {
				err = d.Connect(ctx, *st.LastRequest)
			}
			if err != nil {
				d.Log.Warn("auto-connect failed", "err", err)
			}
		}()
	}
}

// applyBlock engages the firewall allowing only the transport endpoints of
// the given request (so a reconnect remains possible).
func (d *Daemon) applyBlock(req *engine.ConnectRequest) error {
	if !d.Platform.Capabilities().KillSwitch {
		return platform.ErrUnsupported
	}
	pol := platform.Policy{TunnelName: "PatrikVPN", BlockNonTunnel: true, AllowLAN: req.Settings.AllowLAN}
	for _, c := range req.Candidates {
		first := c.Config
		if c.Entry != nil {
			first = *c.Entry
		}
		if ap, err := first.EndpointAddrPort(); err == nil && first.Transport.VLESS == nil {
			pol.Allow = append(pol.Allow, platform.Endpoint{Addr: ap, Proto: "udp"})
		}
	}
	return d.Platform.Firewall().Apply(pol)
}

// Connect connects with control-plane issued configurations (device key) and
// persists the request for recovery/auto-connect.
func (d *Daemon) Connect(ctx context.Context, req engine.ConnectRequest) error {
	return d.connect(ctx, req, nil)
}

// ConnectProfile connects with an imported WireGuard profile.
func (d *Daemon) ConnectProfile(ctx context.Context, id string, s engine.Settings) error {
	ap, cfg, err := d.Profiles.prepare(ctx, id, d.Resolve)
	if err != nil {
		if errors.Is(err, ErrProfileNotFound) {
			return &engine.ConnectError{Code: "profile_not_found", Err: err}
		}
		return &engine.ConnectError{Code: "endpoint_unresolved", Err: err}
	}
	return d.connect(ctx, engine.ConnectRequest{Candidates: []engine.Candidate{{Config: cfg}}, Settings: s}, ap)
}

func (d *Daemon) connect(ctx context.Context, req engine.ConnectRequest, ap *activeProfile) error {
	if req.Settings.HandshakeTimeout == 0 {
		req.Settings.HandshakeTimeout = 15 * time.Second
	}
	// Reject invalid requests before switching keys so a running session is
	// never re-keyed by a request the engine would refuse.
	if err := engine.ValidateConfiguration(req, d.Platform.Capabilities()); err != nil {
		return err
	}
	d.keyMu.Lock()
	d.active = ap
	d.keyMu.Unlock()
	err := d.Engine.Connect(ctx, req)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.recovered = false
	if err == nil {
		r := req
		d.st.Active, d.st.KillSwitch, d.st.LastRequest = true, req.Settings.KillSwitch, &r
		d.st.LastProfileID = ""
		if ap != nil {
			d.st.LastProfileID = ap.id
		}
		d.saveState()
	}
	return err
}

// privateKey returns the key for the current connection: the imported
// profile's key, or the device key for control-plane configurations.
func (d *Daemon) privateKey() (wgkeys.Key, error) {
	d.keyMu.Lock()
	ap := d.active
	d.keyMu.Unlock()
	if ap != nil {
		return ap.privateKey, nil
	}
	return d.Keys.Private()
}

func (d *Daemon) presharedKey() *wgkeys.Key {
	d.keyMu.Lock()
	defer d.keyMu.Unlock()
	if d.active == nil {
		return nil
	}
	return d.active.presharedKey
}

// DeleteProfile removes an imported profile unless it is in use.
func (d *Daemon) DeleteProfile(id string) error {
	d.mu.Lock()
	inUse := d.st.LastProfileID == id && (d.st.Active || d.st.Settings.AlwaysRequireVPN)
	d.mu.Unlock()
	if inUse {
		return errProfileInUse
	}
	if err := d.Profiles.Delete(id); err != nil {
		return err
	}
	d.mu.Lock()
	if d.st.LastProfileID == id {
		d.st.LastProfileID, d.st.LastRequest = "", nil
		d.saveState()
	}
	d.mu.Unlock()
	return nil
}

var errProfileInUse = errors.New("disconnect before deleting the profile in use")

// Disconnect disconnects; with "always require VPN" traffic stays blocked.
func (d *Daemon) Disconnect(ctx context.Context) error {
	err := d.Engine.Disconnect(ctx)
	// After a crash-recovery block there was no live tunnel to close: make sure
	// nothing of the dead session is left behind.
	d.cleanupLeftovers()
	d.mu.Lock()
	d.st.Active, d.recovered = false, false
	settings, last := d.st.Settings, d.st.LastRequest
	d.saveState()
	d.mu.Unlock()
	if settings.AlwaysRequireVPN && last != nil {
		if berr := d.applyBlock(last); berr != nil {
			d.Log.Error("always-require-VPN block failed", "err", berr)
		}
	}
	return err
}

func (d *Daemon) cleanupLeftovers() {
	if c, ok := d.Platform.(platform.LeftoverCleaner); ok {
		if err := c.CleanupLeftovers(); err != nil {
			d.Log.Warn("cleaning up a previous session failed", "err", err)
		}
	}
}

// SettingsSnapshot returns the persisted settings.
func (d *Daemon) SettingsSnapshot() Settings {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.st.Settings
}

// UpdateSettings persists settings.
func (d *Daemon) UpdateSettings(s Settings) error {
	if s.AlwaysRequireVPN && !d.Platform.Capabilities().KillSwitch {
		return platform.ErrUnsupported
	}
	d.mu.Lock()
	d.st.Settings = s
	d.saveState()
	connected := d.st.Active
	last := d.st.LastRequest
	d.mu.Unlock()
	if !s.AlwaysRequireVPN && !connected {
		_ = d.Platform.Firewall().Clear()
	} else if s.AlwaysRequireVPN && !connected && last != nil {
		return d.applyBlock(last)
	}
	return nil
}

// XrayAvailable reports whether obfuscated transports can be used.
func (d *Daemon) XrayAvailable() bool {
	_, err := xray.FindBinary(d.XrayBin)
	return err == nil
}

// Recovered reports whether the daemon is holding a fail-closed block after a crash.
func (d *Daemon) Recovered() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.recovered
}

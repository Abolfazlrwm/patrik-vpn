package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
	"github.com/patrikvpn/patrik-vpn/networking/wgquick"
)

// MaxProfiles bounds the number of imported profiles.
const MaxProfiles = 50

// Errors returned by the profile store.
var (
	ErrProfileNotFound = errors.New("profile not found")
	ErrTooManyProfiles = fmt.Errorf("at most %d profiles can be imported", MaxProfiles)
)

// storedProfile is one imported WireGuard configuration. The whole file is
// encrypted with DPAPI on Windows and readable by the service only.
type storedProfile struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	PrivateKey   string    `json:"private_key"`
	PresharedKey string    `json:"preshared_key,omitempty"`
	Source       string    `json:"source"` // original file, re-parsed on load
	LastAddress  string    `json:"last_address,omitempty"`
	ImportedAt   time.Time `json:"imported_at"`
}

// ProfileInfo is the public view of a profile returned by the API. It never
// contains the private or preshared key.
type ProfileInfo struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Endpoint        string    `json:"endpoint"`
	Addresses       []string  `json:"addresses"`
	DNS             []string  `json:"dns"`
	AllowedIPs      []string  `json:"allowed_ips"`
	FullTunnel      bool      `json:"full_tunnel"`
	PublicKey       string    `json:"public_key"`
	HasPresharedKey bool      `json:"has_preshared_key"`
	Ignored         []string  `json:"ignored"`
	ImportedAt      time.Time `json:"imported_at"`
}

// ProfileStore persists imported profiles.
type ProfileStore struct {
	path string
	mu   sync.Mutex
	list []storedProfile
	ok   bool
}

// NewProfileStore opens (lazily) the profile file in dir.
func NewProfileStore(dir string) *ProfileStore {
	return &ProfileStore{path: filepath.Join(dir, "profiles.json")}
}

func (s *ProfileStore) load() error {
	if s.ok {
		return nil
	}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.ok = true
		return nil
	}
	if err != nil {
		return err
	}
	plain, err := unprotect(raw)
	if err != nil {
		return fmt.Errorf("profiles: cannot decrypt: %w", err)
	}
	if err := json.Unmarshal(plain, &s.list); err != nil {
		return fmt.Errorf("profiles: corrupt file: %w", err)
	}
	s.ok = true
	return nil
}

func (s *ProfileStore) save() error {
	plain, err := json.Marshal(s.list)
	if err != nil {
		return err
	}
	sealed, err := protect(plain)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, sealed, 0o600); err != nil {
		return err
	}
	if err := restrictToService(tmp); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// cleanName validates a user-supplied profile name.
func cleanName(name, fallback string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallback
	}
	if utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", errors.New("name must be at most 64 printable characters")
	}
	return name, nil
}

// Import parses and stores a WireGuard configuration file.
func (s *ProfileStore) Import(name, source string) (ProfileInfo, error) {
	p, err := wgquick.Parse(source)
	if err != nil {
		return ProfileInfo{}, err
	}
	name, err = cleanName(name, p.EndpointHost)
	if err != nil {
		return ProfileInfo{}, err
	}
	idb := make([]byte, 8)
	if _, err := rand.Read(idb); err != nil {
		return ProfileInfo{}, err
	}
	sp := storedProfile{ID: hex.EncodeToString(idb), Name: name, PrivateKey: p.PrivateKey.String(), Source: source,
		ImportedAt: time.Now().UTC().Truncate(time.Second)}
	if p.PresharedKey != nil {
		sp.PresharedKey = p.PresharedKey.String()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return ProfileInfo{}, err
	}
	if len(s.list) >= MaxProfiles {
		return ProfileInfo{}, ErrTooManyProfiles
	}
	s.list = append(s.list, sp)
	if err := s.save(); err != nil {
		s.list = s.list[:len(s.list)-1]
		return ProfileInfo{}, err
	}
	return info(sp, p), nil
}

// List returns the public view of all profiles.
func (s *ProfileStore) List() ([]ProfileInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	out := make([]ProfileInfo, 0, len(s.list))
	for _, sp := range s.list {
		p, err := wgquick.Parse(sp.Source)
		if err != nil {
			continue // cannot happen for files accepted at import
		}
		out = append(out, info(sp, p))
	}
	return out, nil
}

// Delete removes a profile.
func (s *ProfileStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	i := slices.IndexFunc(s.list, func(sp storedProfile) bool { return sp.ID == id })
	if i < 0 {
		return ErrProfileNotFound
	}
	s.list = slices.Delete(s.list, i, i+1)
	return s.save()
}

// activeProfile carries the secrets of the profile being connected.
type activeProfile struct {
	id           string
	privateKey   wgkeys.Key
	presharedKey *wgkeys.Key
}

// prepare loads a profile and resolves its endpoint (falling back to the
// last address that worked, e.g. while the kill switch blocks DNS).
func (s *ProfileStore) prepare(ctx context.Context, id string, resolve func(context.Context, string) ([]netip.Addr, error)) (*activeProfile, vpnconfig.TunnelConfig, error) {
	s.mu.Lock()
	if err := s.load(); err != nil {
		s.mu.Unlock()
		return nil, vpnconfig.TunnelConfig{}, err
	}
	i := slices.IndexFunc(s.list, func(sp storedProfile) bool { return sp.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return nil, vpnconfig.TunnelConfig{}, ErrProfileNotFound
	}
	sp := s.list[i]
	s.mu.Unlock()

	p, err := wgquick.Parse(sp.Source)
	if err != nil {
		return nil, vpnconfig.TunnelConfig{}, err
	}
	var cfg vpnconfig.TunnelConfig
	if p.Config.Peer.Endpoint != "" {
		cfg = p.Resolved(netip.MustParseAddrPort(p.Config.Peer.Endpoint).Addr())
	} else {
		rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		addrs, rerr := resolve(rctx, p.EndpointHost)
		cancel()
		var addr netip.Addr
		if rerr == nil && len(addrs) > 0 {
			addr = preferIPv4(addrs)
		} else if last, perr := netip.ParseAddr(sp.LastAddress); perr == nil {
			addr = last
		} else {
			return nil, vpnconfig.TunnelConfig{}, fmt.Errorf("cannot resolve %s: %v", p.EndpointHost, rerr)
		}
		cfg = p.Resolved(addr)
		if addr.String() != sp.LastAddress {
			s.remember(id, addr.String())
		}
	}
	cfg.ConfigID = "profile-" + sp.ID
	cfg.ServerID = "profile-" + sp.ID
	cfg.ServerName = sp.Name
	priv, err := wgkeys.Parse(sp.PrivateKey)
	if err != nil {
		return nil, vpnconfig.TunnelConfig{}, err
	}
	ap := &activeProfile{id: sp.ID, privateKey: priv}
	if sp.PresharedKey != "" {
		psk, err := wgkeys.Parse(sp.PresharedKey)
		if err != nil {
			return nil, vpnconfig.TunnelConfig{}, err
		}
		ap.presharedKey = &psk
	}
	return ap, cfg, nil
}

func (s *ProfileStore) remember(id, addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == id {
			s.list[i].LastAddress = addr
			_ = s.save()
		}
	}
}

func preferIPv4(addrs []netip.Addr) netip.Addr {
	for _, a := range addrs {
		if a.Unmap().Is4() {
			return a.Unmap()
		}
	}
	return addrs[0]
}

// systemResolve resolves a host with the operating system resolver.
func systemResolve(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

func info(sp storedProfile, p *wgquick.Profile) ProfileInfo {
	full := false
	for _, a := range p.Config.Peer.AllowedIPs {
		if a == "0.0.0.0/0" {
			full = true
		}
	}
	ignored := p.Ignored
	if ignored == nil {
		ignored = []string{}
	}
	dns := p.Config.Interface.DNS
	if dns == nil {
		dns = []string{}
	}
	return ProfileInfo{ID: sp.ID, Name: sp.Name, Endpoint: p.Endpoint(), Addresses: p.Config.Interface.Addresses, DNS: dns,
		AllowedIPs: p.Config.Peer.AllowedIPs, FullTunnel: full, PublicKey: p.PrivateKey.Public().String(),
		HasPresharedKey: p.PresharedKey != nil, Ignored: ignored, ImportedAt: sp.ImportedAt}
}

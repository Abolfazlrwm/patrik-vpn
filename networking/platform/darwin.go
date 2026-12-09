//go:build darwin

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"regexp"
	"strings"
	"sync"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun"
)

// Darwin implements Platform with utun, route(8), networksetup(8) for DNS and
// a pf anchor for the kill switch. Requires root.
type Darwin struct {
	fw *pfFirewall
}

// NewDarwin returns the macOS platform.
func NewDarwin() *Darwin { return &Darwin{fw: &pfFirewall{}} }

// Native returns the platform for the running OS.
func Native() Platform { return NewDarwin() }

// Name implements Platform.
func (*Darwin) Name() string { return "macos" }

// Capabilities implements Platform.
func (*Darwin) Capabilities() Capabilities {
	return Capabilities{KillSwitch: true, StrictDNS: true, DNSControl: true, IPv6: true, CIDRSplit: true, RequiresAdmin: true}
}

// Bind implements Platform.
func (*Darwin) Bind() conn.Bind { return conn.NewDefaultBind() }

// FwMark implements Platform.
func (*Darwin) FwMark() uint32 { return 0 }

// Firewall implements Platform.
func (d *Darwin) Firewall() Firewall { return d.fw }

func run(stdin string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

type darwinTunnel struct {
	dev      tun.Device
	name     string
	routes   [][]string
	savedDNS map[string][]string
}

var gatewayRe = regexp.MustCompile(`gateway:\s*(\S+)`)

func defaultGateway(v6 bool) (string, error) {
	args := []string{"-n", "get", "default"}
	if v6 {
		args = []string{"-n", "get", "-inet6", "default"}
	}
	out, err := run("", "route", args...)
	if err != nil {
		return "", err
	}
	m := gatewayRe.FindStringSubmatch(out)
	if m == nil {
		return "", errors.New("macos: no default gateway")
	}
	return m[1], nil
}

// OpenTunnel implements Platform.
func (d *Darwin) OpenTunnel(cfg TunnelConfig) (Tunnel, error) {
	gw4, _ := defaultGateway(false)
	gw6, _ := defaultGateway(true)
	dev, err := tun.CreateTUN("utun", cfg.MTU)
	if err != nil {
		return nil, fmt.Errorf("macos: create utun: %w", err)
	}
	name, err := dev.Name()
	if err != nil {
		dev.Close()
		return nil, err
	}
	t := &darwinTunnel{dev: dev, name: name}
	if err := t.configure(cfg, gw4, gw6); err != nil {
		_ = t.Close()
		dev.Close()
		return nil, err
	}
	return t, nil
}

func (t *darwinTunnel) configure(cfg TunnelConfig, gw4, gw6 string) error {
	for _, a := range cfg.Addresses {
		var err error
		if a.Addr().Is4() {
			_, err = run("", "ifconfig", t.name, "inet", a.String(), a.Addr().String(), "alias")
		} else {
			_, err = run("", "ifconfig", t.name, "inet6", a.String(), "alias")
		}
		if err != nil {
			return err
		}
	}
	if _, err := run("", "ifconfig", t.name, "mtu", fmt.Sprint(cfg.MTU), "up"); err != nil {
		return err
	}
	// Bypass routes for transport servers via the physical gateway.
	for _, b := range cfg.Bypass {
		gw, fam := gw4, "-inet"
		if b.Is6() {
			gw, fam = gw6, "-inet6"
		}
		if gw == "" {
			return fmt.Errorf("macos: no gateway for bypass %s", b)
		}
		if _, err := run("", "route", "-q", "-n", "add", fam, netip.PrefixFrom(b, b.BitLen()).String(), gw); err != nil {
			return err
		}
		t.routes = append(t.routes, []string{"-q", "-n", "delete", fam, netip.PrefixFrom(b, b.BitLen()).String(), gw})
	}
	for _, r := range cfg.Routes {
		for _, p := range splitDefault(r) {
			fam := "-inet"
			if p.Addr().Is6() {
				fam = "-inet6"
			}
			if _, err := run("", "route", "-q", "-n", "add", fam, p.String(), "-interface", t.name); err != nil {
				return err
			}
			t.routes = append(t.routes, []string{"-q", "-n", "delete", fam, p.String(), "-interface", t.name})
		}
	}
	if len(cfg.DNS) > 0 {
		if err := t.setDNS(cfg.DNS); err != nil {
			return err
		}
	}
	return nil
}

// setDNS points every network service at the tunnel resolvers (as wg-quick
// does on macOS) and remembers the previous settings for restoration.
func (t *darwinTunnel) setDNS(dns []netip.Addr) error {
	out, err := run("", "networksetup", "-listallnetworkservices")
	if err != nil {
		return err
	}
	t.savedDNS = map[string][]string{}
	servers := make([]string, len(dns))
	for i, d := range dns {
		servers[i] = d.String()
	}
	for _, svc := range strings.Split(out, "\n")[1:] {
		svc = strings.TrimSpace(svc)
		if svc == "" || strings.HasPrefix(svc, "*") {
			continue
		}
		prev, _ := run("", "networksetup", "-getdnsservers", svc)
		if strings.Contains(prev, "aren't any") {
			t.savedDNS[svc] = []string{"Empty"}
		} else {
			t.savedDNS[svc] = strings.Fields(prev)
		}
		if _, err := run("", "networksetup", append([]string{"-setdnsservers", svc}, servers...)...); err != nil {
			return err
		}
	}
	return nil
}

func splitDefault(p netip.Prefix) []netip.Prefix {
	if p.Bits() != 0 {
		return []netip.Prefix{p}
	}
	if p.Addr().Is4() {
		return []netip.Prefix{netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("128.0.0.0/1")}
	}
	return []netip.Prefix{netip.MustParsePrefix("::/1"), netip.MustParsePrefix("8000::/1")}
}

func (t *darwinTunnel) Device() tun.Device { return t.dev }
func (t *darwinTunnel) Name() string       { return t.name }

func (t *darwinTunnel) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, address)
}

// Close restores DNS and removes bypass routes.
func (t *darwinTunnel) Close() error {
	var errs []error
	for svc, prev := range t.savedDNS {
		if _, err := run("", "networksetup", append([]string{"-setdnsservers", svc}, prev...)...); err != nil {
			errs = append(errs, err)
		}
	}
	t.savedDNS = nil
	for i := len(t.routes) - 1; i >= 0; i-- {
		_, _ = run("", "route", t.routes[i]...)
	}
	t.routes = nil
	return errors.Join(errs...)
}

// SystemDNS implements Platform via scutil.
func (*Darwin) SystemDNS() ([]netip.Addr, error) {
	out, err := run("", "scutil", "--dns")
	if err != nil {
		return nil, err
	}
	seen := map[netip.Addr]bool{}
	var res []netip.Addr
	for _, line := range strings.Split(out, "\n") {
		if _, v, ok := strings.Cut(line, "nameserver["); ok {
			if _, addr, ok := strings.Cut(v, ": "); ok {
				if a, err := netip.ParseAddr(strings.TrimSpace(addr)); err == nil && !seen[a] {
					seen[a] = true
					res = append(res, a)
				}
			}
		}
	}
	return res, nil
}

var tokenRe = regexp.MustCompile(`Token : (\d+)`)

// pfFirewall loads rules into the com.apple/patrikvpn anchor (evaluated by
// the default macOS ruleset) and holds a pf enable token.
type pfFirewall struct {
	mu     sync.Mutex
	active bool
	token  string
}

// Apply implements Firewall.
func (f *pfFirewall) Apply(p Policy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := run(PfRules(p), "pfctl", "-a", "com.apple/patrikvpn", "-f", "-"); err != nil {
		return err
	}
	if f.token == "" {
		out, err := run("", "pfctl", "-E")
		if err != nil {
			return err
		}
		if m := tokenRe.FindStringSubmatch(out); m != nil {
			f.token = m[1]
		}
	}
	f.active = true
	return nil
}

// Clear implements Firewall.
func (f *pfFirewall) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, err := run("", "pfctl", "-a", "com.apple/patrikvpn", "-F", "all")
	if f.token != "" {
		_, _ = run("", "pfctl", "-X", f.token)
		f.token = ""
	}
	f.active = false
	return err
}

// Active implements Firewall.
func (f *pfFirewall) Active() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

//go:build linux

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun"
)

// Linux policy-routing constants (same scheme as wg-quick).
const (
	linuxMark    = 0xca6c
	linuxTable   = "51820"
	rulePriority = 32760
)

// Linux implements Platform with a TUN device, iproute2 policy routing,
// systemd-resolved for DNS and nftables for the kill switch. Requires root
// (or CAP_NET_ADMIN).
type Linux struct {
	fw  *nftFirewall
	run runner
}

type runner func(stdin string, name string, args ...string) error

func execRunner(stdin, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return nil
}

// NewLinux returns the Linux platform.
func NewLinux() *Linux { return &Linux{fw: &nftFirewall{run: execRunner}, run: execRunner} }

// Native returns the platform for the running OS.
func Native() Platform { return NewLinux() }

// Name implements Platform.
func (*Linux) Name() string { return "linux" }

// Capabilities implements Platform.
func (*Linux) Capabilities() Capabilities {
	_, errNft := exec.LookPath("nft")
	_, errRes := exec.LookPath("resolvectl")
	return Capabilities{KillSwitch: errNft == nil, StrictDNS: errNft == nil, DNSControl: errRes == nil || resolvConfWritable(),
		IPv6: true, CIDRSplit: true, RequiresAdmin: true}
}

// Bind implements Platform.
func (*Linux) Bind() conn.Bind { return conn.NewDefaultBind() }

// FwMark implements Platform.
func (*Linux) FwMark() uint32 { return linuxMark }

// Firewall implements Platform.
func (l *Linux) Firewall() Firewall { return l.fw }

type linuxTunnel struct {
	dev        tun.Device
	name       string
	run        runner
	undo       [][]string
	hasV6      bool
	resolvConf bool // DNS was set by rewriting /etc/resolv.conf (no systemd-resolved)
}

// OpenTunnel implements Platform.
func (l *Linux) OpenTunnel(cfg TunnelConfig) (Tunnel, error) {
	name := cfg.Name
	if name == "" || len(name) > 15 || strings.ContainsAny(name, " /") {
		name = "patrik0"
	}
	dev, err := tun.CreateTUN(name, cfg.MTU)
	if err != nil {
		return nil, fmt.Errorf("linux: create tun: %w", err)
	}
	if real, err := dev.Name(); err == nil {
		name = real
	}
	// A previous session that ended without Close (crash, kill -9) leaves its
	// policy rules and DNS changes behind; remove them so rules never pile up.
	if err := l.CleanupLeftovers(); err != nil {
		dev.Close()
		return nil, err
	}
	t := &linuxTunnel{dev: dev, name: name, run: l.run}
	if err := t.configure(cfg); err != nil {
		_ = t.Close()
		dev.Close()
		return nil, err
	}
	return t, nil
}

func (t *linuxTunnel) ip(args ...string) error { return t.run("", "ip", args...) }

// configure applies addresses, policy routes and DNS. Every change that
// survives the interface is recorded in t.undo.
func (t *linuxTunnel) configure(cfg TunnelConfig) error {
	for _, a := range cfg.Addresses {
		fam := "-4"
		if a.Addr().Is6() {
			fam, t.hasV6 = "-6", true
		}
		if err := t.ip(fam, "address", "add", a.String(), "dev", t.name); err != nil {
			return err
		}
	}
	if err := t.ip("link", "set", "dev", t.name, "mtu", fmt.Sprint(cfg.MTU), "up"); err != nil {
		return err
	}
	families := map[string]bool{}
	for _, r := range cfg.Routes {
		fam := "-4"
		if r.Addr().Is6() {
			fam = "-6"
		}
		families[fam] = true
		if err := t.ip(fam, "route", "add", r.String(), "dev", t.name, "table", linuxTable); err != nil {
			return err
		}
	}
	mark := fmt.Sprintf("0x%x", linuxMark)
	for fam := range families {
		// Everything except the WireGuard socket's own (marked) packets is
		// looked up in the tunnel table first. Unlike wg-quick there is no
		// "main suppress_prefixlength 0" rule: it would let every specific
		// main-table route (the local subnet, container bridges) bypass the
		// tunnel even with "Allow LAN" off. The computed routes are the single
		// source of truth: prefixes left out of table 51820 (LAN when allowed,
		// split-tunnel exclusions, multicast) fall through to main.
		r := []string{fam, "rule", "add", "not", "fwmark", mark, "table", linuxTable, "priority", fmt.Sprint(rulePriority)}
		if err := t.ip(r...); err != nil {
			return err
		}
		t.undo = append(t.undo, append([]string{r[0], "rule", "del"}, r[3:]...))
	}
	// Transport servers of other processes (xray) must use the main table.
	for _, b := range cfg.Bypass {
		fam := "-4"
		if b.Is6() {
			fam = "-6"
		}
		r := []string{fam, "rule", "add", "to", netip.PrefixFrom(b, b.BitLen()).String(), "lookup", "main", "priority", fmt.Sprint(rulePriority - 2)}
		if err := t.ip(r...); err != nil {
			return err
		}
		t.undo = append(t.undo, append([]string{fam, "rule", "del"}, r[3:]...))
	}
	t.undo = append(t.undo, []string{"-4", "route", "flush", "table", linuxTable}, []string{"-6", "route", "flush", "table", linuxTable})
	if len(cfg.DNS) > 0 {
		if _, err := exec.LookPath("resolvectl"); err != nil {
			// No systemd-resolved (Alpine, minimal Debian, containers): point
			// /etc/resolv.conf at the tunnel resolvers and restore it on Close.
			if err := setResolvConf(cfg.DNS); err != nil {
				return fmt.Errorf("linux: set DNS: %w", err)
			}
			t.resolvConf = true
			return nil
		}
		args := []string{"dns", t.name}
		for _, d := range cfg.DNS {
			args = append(args, d.String())
		}
		if err := t.run("", "resolvectl", args...); err != nil {
			return err
		}
		if err := t.run("", "resolvectl", "domain", t.name, "~."); err != nil {
			return err
		}
		_ = t.run("", "resolvectl", "default-route", t.name, "true")
	}
	return nil
}

func (t *linuxTunnel) Device() tun.Device { return t.dev }
func (t *linuxTunnel) Name() string       { return t.name }

func (t *linuxTunnel) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, address)
}

// Close undoes rules, routes and DNS (resolved forgets the link automatically).
func (t *linuxTunnel) Close() error {
	var errs []error
	for i := len(t.undo) - 1; i >= 0; i-- {
		if err := t.ip(t.undo[i]...); err != nil && !strings.Contains(err.Error(), "No such") {
			errs = append(errs, err)
		}
	}
	t.undo = nil
	if t.resolvConf {
		if err := restoreResolvConf(); err != nil {
			errs = append(errs, err)
		}
		t.resolvConf = false
	}
	return errors.Join(errs...)
}

// CleanupLeftovers implements LeftoverCleaner: it deletes the policy rules and
// routing table entries of a session that ended without Close and restores a
// resolv.conf backup. The kill-switch table is deliberately left alone: the
// daemon decides whether to keep blocking (fail closed) or to release it.
func (l *Linux) CleanupLeftovers() error {
	mark := fmt.Sprintf("0x%x", linuxMark)
	for _, fam := range []string{"-4", "-6"} {
		stale := [][]string{
			{fam, "rule", "del", "not", "fwmark", mark, "table", linuxTable, "priority", fmt.Sprint(rulePriority)},
			// Installed by versions before 0.2.0.
			{fam, "rule", "del", "table", "main", "suppress_prefixlength", "0", "priority", fmt.Sprint(rulePriority - 1)},
			{fam, "rule", "del", "lookup", "main", "priority", fmt.Sprint(rulePriority - 2)},
		}
		for _, r := range stale {
			// Delete until the kernel reports there is no such rule (duplicates
			// accumulate if several sessions crashed in a row). Bounded loop.
			for i := 0; i < 64 && l.run("", "ip", r...) == nil; i++ {
			}
		}
		_ = l.run("", "ip", fam, "route", "flush", "table", linuxTable)
	}
	return restoreResolvConf()
}

// resolv.conf management for systems without systemd-resolved. The file is
// rewritten in place (it is often a bind mount or a symlink target) and the
// original content is kept next to it until the tunnel closes.
var (
	resolvConfPath   = "/etc/resolv.conf"
	resolvBackupPath = "/etc/resolv.conf.patrikvpn"
)

func resolvConfWritable() bool {
	f, err := os.OpenFile(resolvConfPath, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	return f.Close() == nil
}

func setResolvConf(servers []netip.Addr) error {
	// A backup left by a crashed session holds the real original: restore it
	// first so the tunnel resolvers are never saved as "the original".
	if err := restoreResolvConf(); err != nil {
		return err
	}
	orig, err := os.ReadFile(resolvConfPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(resolvBackupPath, orig, 0o644); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Written by PATRIK VPN while connected; the previous file is restored on disconnect.\n")
	for _, s := range servers {
		fmt.Fprintf(&b, "nameserver %s\n", s)
	}
	return writeInPlace(resolvConfPath, []byte(b.String()))
}

func restoreResolvConf() error {
	orig, err := os.ReadFile(resolvBackupPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := writeInPlace(resolvConfPath, orig); err != nil {
		return err
	}
	return os.Remove(resolvBackupPath)
}

func writeInPlace(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	return errors.Join(werr, f.Close())
}

// SystemDNS implements Platform by reading resolv.conf (systemd stub excluded).
func (*Linux) SystemDNS() ([]netip.Addr, error) {
	b, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil, err
	}
	return parseResolvConf(string(b)), nil
}

func parseResolvConf(s string) []netip.Addr {
	var out []netip.Addr
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "nameserver" {
			if a, err := netip.ParseAddr(f[1]); err == nil && a.String() != "127.0.0.53" {
				out = append(out, a)
			}
		}
	}
	return out
}

// nftFirewall installs the kill switch as one nftables table.
type nftFirewall struct {
	mu     sync.Mutex
	active bool
	run    runner
}

// Apply implements Firewall.
func (f *nftFirewall) Apply(p Policy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.run(NftRuleset(p), "nft", "-f", "-"); err != nil {
		return err
	}
	f.active = true
	return nil
}

// Clear implements Firewall.
func (f *nftFirewall) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.active {
		_ = f.run("", "nft", "delete", "table", "inet", "patrikvpn")
		return nil
	}
	if err := f.run("", "nft", "delete", "table", "inet", "patrikvpn"); err != nil && !strings.Contains(err.Error(), "No such file") {
		return err
	}
	f.active = false
	return nil
}

// Active implements Firewall.
func (f *nftFirewall) Active() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

//go:build windows

package platform

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"sync"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/windows/tunnel/firewall"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// Windows implements Platform with Wintun (wintun.dll next to the daemon),
// the IP Helper API (addresses, routes, DNS) and the Windows Filtering
// Platform kill switch from wireguard-windows. It requires the daemon to run
// as a service with an unrestricted service SID (see the installer).
type Windows struct {
	fw *windowsFirewall
}

// NewWindows returns the Windows platform.
func NewWindows() *Windows { return &Windows{fw: &windowsFirewall{}} }

// currentLUID is the adapter the firewall should permit (0 = none yet).
var currentLUID struct {
	sync.Mutex
	luid uint64
}

func setCurrentLUID(l uint64) {
	currentLUID.Lock()
	currentLUID.luid = l
	currentLUID.Unlock()
}

func getCurrentLUID() uint64 {
	currentLUID.Lock()
	defer currentLUID.Unlock()
	return currentLUID.luid
}

// Native returns the platform for the running OS.
func Native() Platform { return NewWindows() }

// Name implements Platform.
func (*Windows) Name() string { return "windows" }

// Capabilities implements Platform.
func (*Windows) Capabilities() Capabilities {
	return Capabilities{KillSwitch: true, StrictDNS: true, DNSControl: true, IPv6: true, CIDRSplit: true, RequiresAdmin: true}
}

// Bind implements Platform.
func (*Windows) Bind() conn.Bind { return conn.NewDefaultBind() }

// FwMark implements Platform.
func (*Windows) FwMark() uint32 { return 0 }

// Firewall implements Platform.
func (w *Windows) Firewall() Firewall { return w.fw }

type windowsTunnel struct {
	dev    tun.Device
	luid   winipcfg.LUID
	name   string
	bypass []bypassRoute
}

type bypassRoute struct {
	luid    winipcfg.LUID
	dest    netip.Prefix
	nextHop netip.Addr
}

// OpenTunnel implements Platform.
func (w *Windows) OpenTunnel(cfg TunnelConfig) (Tunnel, error) {
	name := cfg.Name
	if name == "" {
		name = "PatrikVPN"
	}
	// Resolve bypass routes before the tunnel steals the default route.
	var bypass []bypassRoute
	for _, a := range cfg.Bypass {
		r, err := physicalRoute(a)
		if err != nil {
			return nil, fmt.Errorf("windows: no physical route to %s: %w", a, err)
		}
		bypass = append(bypass, r)
	}
	dev, err := tun.CreateTUN(name, cfg.MTU)
	if err != nil {
		return nil, fmt.Errorf("windows: create wintun adapter (is wintun.dll installed next to the daemon?): %w", err)
	}
	nt := dev.(*tun.NativeTun)
	t := &windowsTunnel{dev: dev, luid: winipcfg.LUID(nt.LUID()), name: name}
	if err := t.configure(cfg, bypass); err != nil {
		_ = t.Close()
		dev.Close()
		return nil, err
	}
	setCurrentLUID(nt.LUID())
	return t, nil
}

func physicalRoute(dst netip.Addr) (bypassRoute, error) {
	family := winipcfg.AddressFamily(windows.AF_INET)
	if dst.Is6() {
		family = windows.AF_INET6
	}
	rows, err := winipcfg.GetIPForwardTable2(family)
	if err != nil {
		return bypassRoute{}, err
	}
	// Choose the default route with the lowest metric.
	sort.Slice(rows, func(i, j int) bool { return rows[i].Metric < rows[j].Metric })
	for _, r := range rows {
		if r.DestinationPrefix.PrefixLength != 0 {
			continue
		}
		iface, err := r.InterfaceLUID.Interface()
		if err != nil || iface.OperStatus != winipcfg.IfOperStatusUp || iface.Type == winipcfg.IfTypePropVirtual {
			continue
		}
		return bypassRoute{luid: r.InterfaceLUID, dest: netip.PrefixFrom(dst, dst.BitLen()), nextHop: r.NextHop.Addr()}, nil
	}
	return bypassRoute{}, errors.New("no usable default route")
}

func (t *windowsTunnel) configure(cfg TunnelConfig, bypass []bypassRoute) error {
	for _, family := range []winipcfg.AddressFamily{windows.AF_INET, windows.AF_INET6} {
		iface, err := t.luid.IPInterface(family)
		if err != nil {
			continue
		}
		iface.UseAutomaticMetric = false
		iface.Metric = 0
		if cfg.MTU > 0 {
			iface.NLMTU = uint32(cfg.MTU)
		}
		iface.DadTransmits = 0
		iface.RouterDiscoveryBehavior = winipcfg.RouterDiscoveryDisabled
		if err := iface.Set(); err != nil {
			return fmt.Errorf("windows: set interface metric/mtu: %w", err)
		}
	}
	if err := t.luid.SetIPAddresses(cfg.Addresses); err != nil {
		return fmt.Errorf("windows: set addresses: %w", err)
	}
	var routes []*winipcfg.RouteData
	for _, r := range cfg.Routes {
		for _, p := range splitDefault(r) {
			nh := netip.IPv4Unspecified()
			if p.Addr().Is6() {
				nh = netip.IPv6Unspecified()
			}
			routes = append(routes, &winipcfg.RouteData{Destination: p, NextHop: nh, Metric: 0})
		}
	}
	if err := t.luid.SetRoutes(routes); err != nil {
		return fmt.Errorf("windows: set routes: %w", err)
	}
	for _, b := range bypass {
		if err := b.luid.AddRoute(b.dest, b.nextHop, 0); err != nil && !errors.Is(err, windows.ERROR_OBJECT_ALREADY_EXISTS) {
			return fmt.Errorf("windows: add bypass route %s: %w", b.dest, err)
		}
		t.bypass = append(t.bypass, b)
	}
	var v4, v6 []netip.Addr
	for _, d := range cfg.DNS {
		if d.Is4() {
			v4 = append(v4, d)
		} else {
			v6 = append(v6, d)
		}
	}
	if err := t.luid.SetDNS(windows.AF_INET, v4, nil); err != nil {
		return fmt.Errorf("windows: set dns: %w", err)
	}
	if err := t.luid.SetDNS(windows.AF_INET6, v6, nil); err != nil {
		return fmt.Errorf("windows: set dns6: %w", err)
	}
	return nil
}

// splitDefault replaces a default route by two half routes so the original
// default route stays intact for the bypass routes.
func splitDefault(p netip.Prefix) []netip.Prefix {
	if p.Bits() != 0 {
		return []netip.Prefix{p}
	}
	if p.Addr().Is4() {
		return []netip.Prefix{netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("128.0.0.0/1")}
	}
	return []netip.Prefix{netip.MustParsePrefix("::/1"), netip.MustParsePrefix("8000::/1")}
}

func (t *windowsTunnel) Device() tun.Device { return t.dev }

func (t *windowsTunnel) Name() string { return t.name }

func (t *windowsTunnel) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, address)
}

// Close removes bypass routes; tunnel routes and DNS disappear with the adapter.
func (t *windowsTunnel) Close() error {
	var errs []error
	for _, b := range t.bypass {
		if err := b.luid.DeleteRoute(b.dest, b.nextHop); err != nil && !errors.Is(err, windows.ERROR_NOT_FOUND) {
			errs = append(errs, err)
		}
	}
	t.bypass = nil
	if getCurrentLUID() == uint64(t.luid) {
		setCurrentLUID(0)
	}
	_ = t.luid.FlushDNS(windows.AF_INET)
	_ = t.luid.FlushDNS(windows.AF_INET6)
	return errors.Join(errs...)
}

// SystemDNS implements Platform (DNS servers of all other up interfaces).
func (*Windows) SystemDNS() ([]netip.Addr, error) {
	ifaces, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagDefault)
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range ifaces {
		if a.OperStatus != winipcfg.IfOperStatusUp || a.FriendlyName() == "PatrikVPN" {
			continue
		}
		for d := a.FirstDNSServerAddress; d != nil; d = d.Next {
			if ip, ok := netip.AddrFromSlice(d.Address.IP()); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out, nil
}

// windowsFirewall drives the WFP rules of wireguard-windows.
type windowsFirewall struct {
	mu     sync.Mutex
	active bool
	luid   uint64
}

// Apply implements Firewall. WFP filters are bound to the tunnel interface
// LUID, so the policy is (re)applied after the adapter exists.
func (f *windowsFirewall) Apply(p Policy) error {
	for _, e := range p.Allow {
		if e.Proto == "tcp" {
			return errors.New("windows: the kill switch cannot yet exempt the separate Xray process; use a WireGuard (UDP) transport with the kill switch")
		}
	}
	if p.BlockNonTunnel && p.AllowLAN {
		return errors.New("windows: LAN access cannot be combined with the kill switch on this platform")
	}
	// Before the adapter exists the LUID is 0: everything except this service
	// is blocked until the policy is re-applied with the new adapter.
	luid := getCurrentLUID()
	f.mu.Lock()
	defer f.mu.Unlock()
	firewall.DisableFirewall()
	var dns []netip.Addr
	if p.BlockNonTunnel || p.BlockNonTunnelDNS {
		dns = p.TunnelDNS
	}
	if err := firewall.EnableFirewall(luid, !p.BlockNonTunnel, dns); err != nil {
		f.active = false
		return fmt.Errorf("windows: enable WFP firewall (daemon must run as a service): %w", err)
	}
	f.active, f.luid = true, luid
	return nil
}

// Clear implements Firewall.
func (f *windowsFirewall) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	firewall.DisableFirewall()
	f.active = false
	return nil
}

// Active implements Firewall.
func (f *windowsFirewall) Active() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

package platform

import (
	"fmt"
	"net/netip"
	"strings"
)

var lan4 = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16"}
var lan6 = []string{"fe80::/10", "fc00::/7"}

func ruleAddrs(addrs []netip.Addr, v6 bool) []string {
	var out []string
	for _, a := range addrs {
		if a.Is6() == v6 {
			out = append(out, a.String())
		}
	}
	return out
}

// NftRuleset renders the nftables kill switch / strict-DNS policy. It is a
// pure function so it can be unit tested on any OS.
func NftRuleset(p Policy) string {
	var b strings.Builder
	// Idempotent replace: create, delete, recreate.
	b.WriteString("add table inet patrikvpn\ndelete table inet patrikvpn\ntable inet patrikvpn {\n")
	tun := fmt.Sprintf("%q", p.TunnelName)
	dns4, dns6 := ruleAddrs(p.TunnelDNS, false), ruleAddrs(p.TunnelDNS, true)
	writeDNS := func(indent string) {
		// DNS may only go to the tunnel resolvers, through the tunnel.
		if len(dns4) > 0 {
			fmt.Fprintf(&b, "%soifname %s ip daddr { %s } meta l4proto { tcp, udp } th dport 53 accept\n", indent, tun, strings.Join(dns4, ", "))
		}
		if len(dns6) > 0 {
			fmt.Fprintf(&b, "%soifname %s ip6 daddr { %s } meta l4proto { tcp, udp } th dport 53 accept\n", indent, tun, strings.Join(dns6, ", "))
		}
		fmt.Fprintf(&b, "%soifname != \"lo\" meta l4proto { tcp, udp } th dport { 53, 853 } drop\n", indent)
	}
	if !p.BlockNonTunnel {
		b.WriteString("  chain output {\n    type filter hook output priority 0; policy accept;\n")
		if p.BlockNonTunnelDNS {
			writeDNS("    ")
		}
		b.WriteString("  }\n}\n")
		return b.String()
	}
	b.WriteString("  chain output {\n    type filter hook output priority 0; policy drop;\n")
	b.WriteString("    oifname \"lo\" accept\n")
	// The kill switch always includes DNS leak protection (LAN resolvers too).
	writeDNS("    ")
	fmt.Fprintf(&b, "    oifname %s accept\n", tun)
	fmt.Fprintf(&b, "    meta mark 0x%x accept\n", 0xca6c)
	for _, e := range p.Allow {
		fam := "ip"
		if e.Addr.Addr().Is6() {
			fam = "ip6"
		}
		fmt.Fprintf(&b, "    %s daddr %s %s dport %d accept\n", fam, e.Addr.Addr(), e.Proto, e.Addr.Port())
	}
	b.WriteString("    udp sport 68 udp dport 67 accept\n    udp sport 546 udp dport 547 accept\n")
	b.WriteString("    icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } accept\n")
	if p.AllowLAN {
		fmt.Fprintf(&b, "    ip daddr { %s } accept\n    ip6 daddr { %s } accept\n", strings.Join(lan4, ", "), strings.Join(lan6, ", "))
	}
	b.WriteString("    counter drop\n  }\n")
	b.WriteString("  chain input {\n    type filter hook input priority 0; policy drop;\n")
	b.WriteString("    iifname \"lo\" accept\n    ct state established,related accept\n")
	fmt.Fprintf(&b, "    iifname %s accept\n", tun)
	b.WriteString("    udp sport 67 udp dport 68 accept\n    udp sport 547 udp dport 546 accept\n")
	b.WriteString("    icmpv6 type { nd-router-advert, nd-neighbor-solicit, nd-neighbor-advert } accept\n")
	if p.AllowLAN {
		fmt.Fprintf(&b, "    ip saddr { %s } accept\n    ip6 saddr { %s } accept\n", strings.Join(lan4, ", "), strings.Join(lan6, ", "))
	}
	b.WriteString("    counter drop\n  }\n}\n")
	return b.String()
}

// PfRules renders the macOS pf anchor for the policy.
func PfRules(p Policy) string {
	var b strings.Builder
	dnsList := func(v6 bool) string { return strings.Join(ruleAddrs(p.TunnelDNS, v6), ", ") }
	if !p.BlockNonTunnel {
		if p.BlockNonTunnelDNS {
			if d := dnsList(false); d != "" {
				fmt.Fprintf(&b, "pass out quick on %s proto { tcp, udp } to { %s } port 53\n", p.TunnelName, d)
			}
			b.WriteString("block drop out quick proto { tcp, udp } to any port { 53, 853 }\n")
		}
		return b.String()
	}
	b.WriteString("pass quick on lo0 all\n")
	if d := dnsList(false); d != "" {
		fmt.Fprintf(&b, "pass out quick on %s proto { tcp, udp } to { %s } port 53\n", p.TunnelName, d)
	}
	if d := dnsList(true); d != "" {
		fmt.Fprintf(&b, "pass out quick on %s inet6 proto { tcp, udp } to { %s } port 53\n", p.TunnelName, d)
	}
	b.WriteString("block drop out quick proto { tcp, udp } to any port { 53, 853 }\n")
	fmt.Fprintf(&b, "pass quick on %s all\n", p.TunnelName)
	for _, e := range p.Allow {
		fmt.Fprintf(&b, "pass out quick proto %s to %s port %d keep state\n", e.Proto, e.Addr.Addr(), e.Addr.Port())
	}
	b.WriteString("pass out quick proto udp from any port 68 to any port 67 keep state\n")
	b.WriteString("pass out quick inet6 proto udp from any port 546 to any port 547 keep state\n")
	b.WriteString("pass quick inet6 proto icmp6 icmp6-type { neighbrsol, neighbradv, routersol, routeradv }\n")
	if p.AllowLAN {
		fmt.Fprintf(&b, "pass quick to { %s } keep state\n", strings.Join(append(append([]string{}, lan4...), lan6...), ", "))
	}
	b.WriteString("block drop quick all\n")
	return b.String()
}

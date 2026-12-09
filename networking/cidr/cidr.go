// Package cidr computes routed prefix sets for split tunneling: the minimal
// list of prefixes covering "include" minus "exclude", per address family.
package cidr

import (
	"net/netip"
	"sort"
)

// Subtract returns the minimal set of prefixes covering include \ exclude.
func Subtract(include, exclude []netip.Prefix) []netip.Prefix {
	var out []netip.Prefix
	for _, in := range include {
		out = append(out, subtractOne(in.Masked(), exclude)...)
	}
	return Normalize(out)
}

func subtractOne(p netip.Prefix, exclude []netip.Prefix) []netip.Prefix {
	overlaps := false
	for _, ex := range exclude {
		if ex.Addr().BitLen() != p.Addr().BitLen() {
			continue
		}
		ex = ex.Masked()
		if ex.Bits() <= p.Bits() && ex.Contains(p.Addr()) {
			return nil // p is fully excluded
		}
		if p.Contains(ex.Addr()) {
			overlaps = true
		}
	}
	if !overlaps {
		return []netip.Prefix{p}
	}
	lo, hi := split(p)
	return append(subtractOne(lo, exclude), subtractOne(hi, exclude)...)
}

// split halves a prefix (p must not be a host prefix).
func split(p netip.Prefix) (netip.Prefix, netip.Prefix) {
	bits := p.Bits() + 1
	lo := netip.PrefixFrom(p.Addr(), bits)
	b := p.Addr().AsSlice()
	idx := p.Bits() / 8
	b[idx] |= 0x80 >> (p.Bits() % 8)
	hiAddr, _ := netip.AddrFromSlice(b)
	return lo, netip.PrefixFrom(hiAddr, bits)
}

// Normalize sorts, removes prefixes contained in others and merges siblings.
func Normalize(in []netip.Prefix) []netip.Prefix {
	ps := make([]netip.Prefix, 0, len(in))
	for _, p := range in {
		if p.IsValid() {
			ps = append(ps, p.Masked())
		}
	}
	for changed := true; changed; {
		changed = false
		sort.Slice(ps, func(i, j int) bool {
			if c := ps[i].Addr().Compare(ps[j].Addr()); c != 0 {
				return c < 0
			}
			return ps[i].Bits() < ps[j].Bits()
		})
		out := ps[:0]
		for _, p := range ps {
			if n := len(out); n > 0 {
				last := out[n-1]
				if last.Addr().BitLen() == p.Addr().BitLen() && last.Bits() <= p.Bits() && last.Contains(p.Addr()) {
					changed = changed || last != p
					continue // contained
				}
				if last.Bits() == p.Bits() && last.Bits() > 0 && last.Addr().BitLen() == p.Addr().BitLen() {
					parent := netip.PrefixFrom(last.Addr(), last.Bits()-1).Masked()
					if parent.Addr() == last.Addr() && parent.Contains(p.Addr()) {
						out[n-1] = parent // merge siblings
						changed = true
						continue
					}
				}
			}
			out = append(out, p)
		}
		ps = out
	}
	return ps
}

// LAN returns the private/link-local ranges excluded when LAN access is allowed.
func LAN() []netip.Prefix {
	return []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("fe80::/10"), netip.MustParsePrefix("fc00::/7"),
	}
}

// Multicast returns ranges that never belong in a tunnel.
func Multicast() []netip.Prefix {
	return []netip.Prefix{netip.MustParsePrefix("224.0.0.0/4"), netip.MustParsePrefix("255.255.255.255/32"), netip.MustParsePrefix("ff00::/8")}
}

// HostPrefix returns the /32 or /128 prefix of an address.
func HostPrefix(a netip.Addr) netip.Prefix {
	return netip.PrefixFrom(a, a.BitLen())
}

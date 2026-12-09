package vpn

import (
	"net/netip"
	"testing"
	"time"
)

func TestAllocateAddress(t *testing.T) {
	subnet := netip.MustParsePrefix("10.64.0.0/29") // hosts .1-.6, .1 is gateway
	used := map[netip.Addr]bool{}
	var got []string
	for {
		a, off, err := allocateAddress(subnet, used)
		if err != nil {
			break
		}
		if off < 2 {
			t.Fatalf("allocated reserved offset %d", off)
		}
		used[a] = true
		got = append(got, a.String())
	}
	want := []string{"10.64.0.2", "10.64.0.3", "10.64.0.4", "10.64.0.5", "10.64.0.6"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	// Freed addresses are reused lowest-first.
	delete(used, netip.MustParseAddr("10.64.0.3"))
	if a, _, _ := allocateAddress(subnet, used); a.String() != "10.64.0.3" {
		t.Fatalf("expected reuse of .3, got %s", a)
	}
	if _, _, err := allocateAddress(netip.MustParsePrefix("fd00::/64"), used); err == nil {
		t.Fatal("IPv6 subnet must be rejected for IPv4 allocation")
	}
}

func TestOffsetAddressAndGateway(t *testing.T) {
	if g := Gateway(netip.MustParsePrefix("10.64.0.0/16")); g.String() != "10.64.0.1" {
		t.Fatalf("gateway %s", g)
	}
	if a := offsetAddress(netip.MustParsePrefix("fd64:1:2::/64"), 300); a.String() != "fd64:1:2::12c" {
		t.Fatalf("ipv6 offset %s", a)
	}
	if a := offsetAddress(netip.MustParsePrefix("10.64.0.0/16"), 256+5); a.String() != "10.64.1.5" {
		t.Fatalf("carry %s", a)
	}
}

func f(v float64) *float64 { return &v }

func TestScoreAndRank(t *testing.T) {
	base := Candidate{Online: true, Tier: "free", Protocols: []string{"wireguard"}, HeartbeatAge: 5 * time.Second}
	near := base
	near.ServerID, near.LatencyMS, near.LoadPercent = "near", f(15), 85
	far := base
	far.ServerID, far.LatencyMS, far.LoadPercent = "far", f(120), 10
	nearIdle := base
	nearIdle.ServerID, nearIdle.LatencyMS, nearIdle.LoadPercent = "near-idle", f(20), 5
	offline := base
	offline.ServerID, offline.Online = "offline", false
	premium := base
	premium.ServerID, premium.Tier, premium.LatencyMS = "premium", "premium", f(5)
	noProto := base
	noProto.ServerID, noProto.Protocols = "no-proto", []string{}

	ranked := Rank([]Candidate{near, far, nearIdle, offline, premium, noProto}, Preference{Protocol: "wireguard"})
	if ranked[0].ServerID != "near-idle" {
		t.Fatalf("best should be near-idle, got %+v", ranked)
	}
	excluded := map[string]string{}
	for _, r := range ranked {
		if r.Excluded != "" {
			excluded[r.ServerID] = r.Excluded
		}
	}
	if excluded["offline"] != "offline" || excluded["premium"] != "plan" || excluded["no-proto"] != "protocol_unsupported" {
		t.Fatalf("unexpected exclusions %v", excluded)
	}
	// A heavily loaded nearby server must not automatically beat a lightly loaded one.
	if Score(near, Preference{}).Score >= Score(nearIdle, Preference{}).Score {
		t.Fatal("load should penalize the near server")
	}
	// Country preference is a bonus, not an override of reachability.
	unreachable := base
	unreachable.ServerID, unreachable.CountryCode, unreachable.LatencyFailed = "pref", "DE", true
	if s := Score(unreachable, Preference{CountryCode: "DE"}); s.Excluded != "unreachable" {
		t.Fatalf("unreachable preferred server should be excluded: %+v", s)
	}
}

func TestPrivacyModesAreConcrete(t *testing.T) {
	ids := map[string]PrivacySettings{}
	for _, m := range PrivacyModes {
		ids[m.ID] = m.Settings
	}
	if !ids["maximum"].KillSwitch || ids["maximum"].AllowLAN || !ids["maximum"].Multihop {
		t.Fatal("maximum mode must enable kill switch, block LAN and use multihop")
	}
	if ids["standard"].KillSwitch || !ids["standard"].BlockIPv6Leaks {
		t.Fatal("standard mode settings changed unexpectedly")
	}
	if !ids["enhanced"].KillSwitch || ids["enhanced"].DNSMode != "tunnel_strict" {
		t.Fatal("enhanced mode must use kill switch and strict DNS")
	}
}

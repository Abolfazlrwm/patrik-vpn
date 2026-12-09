package engine

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"time"
)

// Check is one diagnostic result.
type Check struct {
	ID     string `json:"id"`
	Status string `json:"status"` // pass | warn | fail | skip
	Detail string `json:"detail"`
}

// Diagnostics is a full report.
type Diagnostics struct {
	GeneratedAt  time.Time `json:"generated_at"`
	Platform     string    `json:"platform"`
	State        State     `json:"state"`
	Checks       []Check   `json:"checks"`
	Capabilities any       `json:"capabilities"`
}

// Diagnostics runs connection checks. Only local, privacy-preserving data is
// collected (no destinations, no browsing data).
func (e *Engine) Diagnostics(ctx context.Context) Diagnostics {
	st := e.Status()
	d := Diagnostics{GeneratedAt: e.opts.Now().UTC(), Platform: e.opts.Platform.Name(), State: st.State,
		Capabilities: e.opts.Platform.Capabilities()}
	add := func(id, status, detail string) {
		d.Checks = append(d.Checks, Check{ID: id, Status: status, Detail: detail})
	}

	e.mu.Lock()
	sess := e.sess
	req := e.req
	e.mu.Unlock()
	if sess == nil {
		add("tunnel", "skip", "not connected")
		if e.opts.Platform.Firewall().Active() {
			add("kill_switch", "pass", "kill switch is blocking traffic outside the tunnel")
		}
		return d
	}
	p, ok, err := sess.dev.Peer(sess.peer)
	switch {
	case err != nil || !ok:
		add("handshake", "fail", "peer state unavailable")
	case p.LastHandshake.IsZero():
		add("handshake", "fail", "no handshake yet")
	default:
		age := e.opts.Now().Sub(p.LastHandshake).Round(time.Second)
		status := "pass"
		if age > 3*time.Minute {
			status = "fail"
		} else if age > 150*time.Second {
			status = "warn"
		}
		add("handshake", status, fmt.Sprintf("last handshake %s ago; rx %d B, tx %d B", age, p.RxBytes, p.TxBytes))
	}
	if err := sess.transport.Err(); err != nil {
		add("transport", "fail", err.Error())
	} else {
		add("transport", "pass", "transport "+sess.transport.Kind()+" healthy")
	}
	cfg := sess.cand.Config
	if len(cfg.Interface.DNS) > 0 {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, rtt, err := queryThroughTunnel(pctx, sess.tunnel.DialContext, cfg.Interface.DNS[0], cfg.Health.DNSProbeName)
		cancel()
		if err != nil {
			add("dns_tunnel", "fail", "tunnel resolver did not answer: "+err.Error())
		} else {
			add("dns_tunnel", "pass", fmt.Sprintf("tunnel resolver answered in %s", rtt.Round(time.Millisecond)))
		}
	}
	tunnelDNS := parseAddrs(cfg.Interface.DNS)
	if sys, err := e.opts.Platform.SystemDNS(); err == nil {
		var foreign []string
		for _, a := range sys {
			if !slices.Contains(tunnelDNS, a) && !a.IsLoopback() {
				foreign = append(foreign, a.String())
			}
		}
		strict := req != nil && req.Settings.DNSMode == "tunnel_strict" && e.opts.Platform.Firewall().Active()
		switch {
		case len(foreign) == 0:
			add("dns_leak", "pass", "only tunnel DNS servers are configured")
		case strict:
			add("dns_leak", "pass", fmt.Sprintf("other resolvers configured (%v) but blocked by strict DNS", foreign))
		default:
			add("dns_leak", "warn", fmt.Sprintf("non-tunnel resolvers configured: %v; enable strict DNS to block them", foreign))
		}
	} else {
		add("dns_leak", "skip", "system resolver inspection not available on "+e.opts.Platform.Name())
	}
	if req != nil {
		routes, _ := Routes(cfg, req.Settings)
		v6Routed := slices.ContainsFunc(routes, func(p netip.Prefix) bool { return p.Addr().Is6() && p.Bits() <= 1 })
		hasV6 := slices.ContainsFunc(cfg.Interface.Addresses, func(a string) bool {
			p, err := netip.ParsePrefix(a)
			return err == nil && p.Addr().Is6()
		})
		switch {
		case hasV6:
			add("ipv6", "pass", "IPv6 is carried inside the tunnel")
		case v6Routed:
			add("ipv6", "pass", "no IPv6 in tunnel; IPv6 is routed into the tunnel and dropped (no leak)")
		default:
			add("ipv6", "warn", "IPv6 is not protected with the current split-tunnel settings")
		}
		switch {
		case req.Settings.KillSwitch && e.opts.Platform.Firewall().Active():
			add("kill_switch", "pass", "active")
		case req.Settings.KillSwitch:
			add("kill_switch", "fail", "requested but not active")
		default:
			add("kill_switch", "warn", "disabled")
		}
	}
	return d
}

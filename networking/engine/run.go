package engine

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Connect establishes a tunnel using the first working candidate. It returns
// once the engine is Connected or every candidate failed.
func (e *Engine) Connect(ctx context.Context, req ConnectRequest) error {
	if err := ValidateConfiguration(req, e.opts.Platform.Capabilities()); err != nil {
		return err
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	e.teardown(false) // replace any existing session, keeping the firewall
	e.mu.Lock()
	e.req = &req
	e.mu.Unlock()
	e.setState(StateConnecting, func(s *Status) { s.Error = nil; s.ReconnectAttempt = 0; s.Hops = nil })
	sess, err := e.tryCandidates(ctx, req, 0)
	if err != nil {
		if !req.Settings.KillSwitch {
			_ = e.opts.Platform.Firewall().Clear()
		}
		e.setState(StateError, func(s *Status) { s.Error = &ErrorInfo{Code: codeOf(err), Message: err.Error()} })
		return err
	}
	e.activate(sess, req)
	return nil
}

// tryCandidates attempts candidates in order starting at start.
func (e *Engine) tryCandidates(ctx context.Context, req ConnectRequest, start int) (*session, error) {
	var errs []error
	n := len(req.Candidates)
	for i := 0; i < n; i++ {
		cand := req.Candidates[(start+i)%n]
		if ctx.Err() != nil {
			return nil, &ConnectError{Code: "canceled", Err: ctx.Err()}
		}
		sess, err := e.establish(ctx, cand, req.Settings)
		if err == nil {
			return sess, nil
		}
		e.log.Warn("candidate failed", "server", cand.Config.ServerName, "err", err)
		errs = append(errs, err)
	}
	if len(errs) == 1 {
		return nil, errs[0]
	}
	return nil, &ConnectError{Code: codeOf(errs[len(errs)-1]), Err: errors.Join(errs...)}
}

func hopsOf(sess *session) []Hop {
	c := sess.cand.Config
	if sess.cand.Entry == nil {
		return []Hop{{Role: "single", ServerID: c.ServerID, ServerName: c.ServerName, CountryCode: c.CountryCode,
			Protocol: c.Protocol, Transport: sess.transport.Kind()}}
	}
	en := sess.cand.Entry
	return []Hop{
		{Role: "entry", ServerID: en.ServerID, ServerName: en.ServerName, CountryCode: en.CountryCode, Protocol: en.Protocol, Transport: sess.transport.Kind()},
		{Role: "exit", ServerID: c.ServerID, ServerName: c.ServerName, CountryCode: c.CountryCode, Protocol: c.Protocol, Transport: "udp-in-tunnel"},
	}
}

func (e *Engine) activate(sess *session, req ConnectRequest) {
	monCtx, cancel := context.WithCancel(context.Background())
	e.mu.Lock()
	e.sess = sess
	e.cancelMo = cancel
	e.mu.Unlock()
	e.statsMu.Lock()
	e.lastRx, e.lastTx, e.lastAt = 0, 0, e.opts.Now()
	e.lastStats = Stats{}
	e.statsMu.Unlock()
	hs := sess.started
	e.setState(StateConnected, func(s *Status) {
		s.Hops = hopsOf(sess)
		s.Multihop = sess.cand.Entry != nil
		s.Addresses = sess.cand.Config.Interface.Addresses
		s.DNS = sess.cand.Config.Interface.DNS
		s.ConfigID = sess.cand.Config.ConfigID
		s.Error = nil
		s.LastHandshake = &hs
	})
	go e.monitor(monCtx, sess, req)
}

// teardown stops the monitor and closes the session. The firewall is only
// cleared when clearFirewall is true (explicit disconnect).
func (e *Engine) teardown(clearFirewall bool) {
	e.mu.Lock()
	sess, cancel := e.sess, e.cancelMo
	e.sess, e.cancelMo = nil, nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if sess != nil {
		sess.close()
	}
	if clearFirewall {
		if err := e.opts.Platform.Firewall().Clear(); err != nil {
			e.log.Error("clearing firewall failed", "err", err)
		}
	}
}

// Disconnect closes the tunnel and releases the kill switch.
func (e *Engine) Disconnect(_ context.Context) error {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	e.setState(StateDisconnecting, nil)
	e.teardown(true)
	e.mu.Lock()
	e.req = nil
	e.mu.Unlock()
	e.setState(StateDisconnected, func(s *Status) {
		s.Hops, s.Addresses, s.DNS, s.LastHandshake, s.ConfigID, s.Error, s.Multihop, s.ReconnectAttempt = nil, nil, nil, nil, "", nil, false, 0
	})
	return nil
}

// Reconnect re-establishes the last connection.
func (e *Engine) Reconnect(ctx context.Context) error {
	e.mu.Lock()
	req := e.req
	e.mu.Unlock()
	if req == nil {
		return &ConnectError{Code: "not_connected", Err: errors.New("there is no connection to re-establish")}
	}
	return e.Connect(ctx, *req)
}

// monitor watches handshakes, transport health and in-tunnel DNS; on failure
// it fails over (if enabled) while the firewall keeps blocking leaks.
func (e *Engine) monitor(ctx context.Context, sess *session, req ConnectRequest) {
	t := time.NewTicker(e.opts.MonitorInterval)
	defer t.Stop()
	lastHealth := e.opts.Now()
	healthFailures := 0
	// Dead-peer detection between scheduled health checks: packets are being
	// sent but nothing has come back for stallWindow (WireGuard itself retries
	// a handshake after ~15 s without replies). Persistent keepalives are not
	// answered, so an idle healthy tunnel only costs one extra probe per
	// keepalive interval.
	var lastRx, lastTx uint64
	var stalledSince time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := e.opts.Now()
		e.sampleStats(sess)
		reason := ""
		if err := sess.transport.Err(); err != nil {
			reason = "transport_failed: " + err.Error()
		}
		stalled := false
		if p, ok, err := sess.dev.Peer(sess.peer); err == nil && ok {
			hs := p.LastHandshake
			e.mu.Lock()
			if !hs.IsZero() {
				e.status.LastHandshake = &hs
			}
			e.mu.Unlock()
			// WireGuard rejects sessions older than 180 s; with keepalives a
			// healthy peer re-handshakes every ~2 minutes.
			if !hs.IsZero() && now.Sub(hs) > 3*time.Minute+e.opts.MonitorInterval {
				reason = "handshake_stale"
			}
			switch {
			case p.RxBytes != lastRx:
				stalledSince = time.Time{}
			case p.TxBytes != lastTx && stalledSince.IsZero():
				stalledSince = now
			}
			stalled = !stalledSince.IsZero() && now.Sub(stalledSince) >= stallWindow
			lastRx, lastTx = p.RxBytes, p.TxBytes
		}
		// A failed probe is re-checked on the next tick rather than after a
		// full health interval, so a dead server is detected in seconds.
		due := now.Sub(lastHealth) >= e.opts.HealthInterval || healthFailures > 0 || stalled
		if reason == "" && due {
			lastHealth = now
			pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			err := probeDNS(pctx, sess.tunnel.DialContext, sess.cand.Config)
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				healthFailures++
				e.log.Warn("health check failed", "failures", healthFailures, "stalled", stalled, "err", err)
				if healthFailures >= 2 {
					reason = "health_check_failed"
				}
			} else {
				healthFailures = 0
				stalledSince = time.Time{}
			}
		}
		if reason != "" {
			go e.failover(sess, req, reason)
			return
		}
	}
}

// stallWindow is how long outgoing traffic may go unanswered before the
// monitor probes the tunnel outside the regular health interval.
const stallWindow = 10 * time.Second

// failover replaces a failed session. The firewall policy remains in force
// throughout so no traffic escapes while no tunnel is up.
func (e *Engine) failover(failed *session, req ConnectRequest, reason string) {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	e.mu.Lock()
	current := e.sess
	e.mu.Unlock()
	if current != failed {
		return // superseded by a user action
	}
	e.log.Warn("connection lost", "reason", reason)
	e.teardown(false)
	if !req.Settings.AutoReconnect {
		e.setState(StateError, func(s *Status) {
			s.Error = &ErrorInfo{Code: "connection_lost", Message: "connection lost: " + reason}
		})
		return
	}
	maxAttempts := e.opts.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = 3 * len(req.Candidates)
	}
	start := 0
	for i, c := range req.Candidates { // prefer the next server first
		if c.Config.ConfigID == failed.cand.Config.ConfigID {
			start = (i + 1) % len(req.Candidates)
		}
	}
	backoff := time.Second
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		e.setState(StateReconnecting, func(s *Status) {
			s.ReconnectAttempt = attempt
			s.Error = &ErrorInfo{Code: "reconnecting", Message: "connection lost (" + reason + "), reconnecting"}
		})
		cand := req.Candidates[(start+attempt-1)%len(req.Candidates)]
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		sess, err := e.establish(ctx, cand, req.Settings)
		cancel()
		if err == nil {
			e.activate(sess, req)
			return
		}
		e.log.Warn("reconnect attempt failed", "attempt", attempt, "server", cand.Config.ServerName, "err", err)
		time.Sleep(backoff)
		backoff = min(backoff*2, e.opts.MaxBackoff)
	}
	e.setState(StateError, func(s *Status) {
		s.Error = &ErrorInfo{Code: "reconnect_failed", Message: fmt.Sprintf("could not reconnect after %d attempts; traffic stays blocked if the kill switch is on", maxAttempts)}
	})
}

func (e *Engine) sampleStats(sess *session) {
	p, ok, err := sess.dev.Peer(sess.peer)
	if err != nil || !ok {
		return
	}
	now := e.opts.Now()
	e.statsMu.Lock()
	defer e.statsMu.Unlock()
	st := Stats{RxBytes: p.RxBytes, TxBytes: p.TxBytes, SessionSeconds: now.Sub(sess.started).Seconds(),
		Source: "local WireGuard device counters"}
	if dt := now.Sub(e.lastAt).Seconds(); dt > 0 && !e.lastAt.IsZero() && p.RxBytes >= e.lastRx && p.TxBytes >= e.lastTx {
		st.RxRate = float64(p.RxBytes-e.lastRx) / dt
		st.TxRate = float64(p.TxBytes-e.lastTx) / dt
	}
	if !p.LastHandshake.IsZero() {
		hs := p.LastHandshake
		age := now.Sub(hs).Seconds()
		st.LastHandshake, st.HandshakeAgeSec = &hs, &age
	}
	e.lastRx, e.lastTx, e.lastAt = p.RxBytes, p.TxBytes, now
	e.lastStats = st
}

// Statistics returns current local counters.
func (e *Engine) Statistics() Stats {
	e.mu.Lock()
	sess := e.sess
	e.mu.Unlock()
	if sess == nil {
		return Stats{Source: "local WireGuard device counters"}
	}
	e.sampleStats(sess)
	e.statsMu.Lock()
	defer e.statsMu.Unlock()
	return e.lastStats
}

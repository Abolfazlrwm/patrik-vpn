// Package workers runs periodic maintenance jobs. Each job takes a Postgres
// advisory lock so that only one API replica executes it at a time.
package workers

import (
	"context"
	"hash/fnv"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/patrikvpn/patrik-vpn/backend/internal/billing"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
	"github.com/patrikvpn/patrik-vpn/backend/internal/vpn"
)

// Job is a periodic task.
type Job struct {
	Name     string
	Interval time.Duration
	Run      func(ctx context.Context) error
}

// Runner schedules jobs.
type Runner struct {
	Pool    *pgxpool.Pool
	Jobs    []Job
	Metrics *prometheus.CounterVec // job runs by name and result
}

// Start launches every job; they stop when ctx is cancelled.
func (r *Runner) Start(ctx context.Context) {
	for _, j := range r.Jobs {
		go r.loop(ctx, j)
	}
}

func (r *Runner) loop(ctx context.Context, j Job) {
	// Small staggered start so replicas do not contend at boot.
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Duration(lockKey(j.Name)%5000) * time.Millisecond):
	}
	t := time.NewTicker(j.Interval)
	defer t.Stop()
	for {
		r.runOnce(ctx, j)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func lockKey(name string) int64 {
	h := fnv.New64a()
	h.Write([]byte("patrik-job:" + name))
	return int64(h.Sum64() & 0x7fffffffffffffff)
}

func (r *Runner) runOnce(ctx context.Context, j Job) {
	conn, err := r.Pool.Acquire(ctx)
	if err != nil {
		return
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey(j.Name)).Scan(&locked); err != nil || !locked {
		return
	}
	defer func() { _, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, lockKey(j.Name)) }()
	jobCtx, cancel := context.WithTimeout(ctx, max(j.Interval, time.Minute))
	defer cancel()
	start := time.Now()
	err = j.Run(jobCtx)
	result := "ok"
	if err != nil {
		result = "error"
		slog.ErrorContext(ctx, "job failed", "job", j.Name, "err", err)
	} else {
		slog.DebugContext(ctx, "job done", "job", j.Name, "duration_ms", time.Since(start).Milliseconds())
	}
	if r.Metrics != nil {
		r.Metrics.WithLabelValues(j.Name, result).Inc()
	}
}

// Deps are the services jobs need.
type Deps struct {
	Pool                       *pgxpool.Pool
	Peers                      *vpn.Peers
	Billing                    *billing.Service
	NodeOfflineAfter           time.Duration
	ConnectionHistoryRetention time.Duration
	SecurityEventRetention     time.Duration
	AuditLogRetention          time.Duration
	PeerIdleRevokeAfter        time.Duration
}

// DefaultJobs returns the standard job set.
func DefaultJobs(d Deps) []Job {
	return []Job{
		{Name: "node-offline-alerts", Interval: 30 * time.Second, Run: d.nodeOffline},
		{Name: "subscription-lifecycle", Interval: 5 * time.Minute, Run: d.subscriptions},
		{Name: "idle-peer-revocation", Interval: time.Hour, Run: d.idlePeers},
		{Name: "data-retention", Interval: time.Hour, Run: d.retention},
	}
}

func (d Deps) nodeOffline(ctx context.Context) error {
	_, err := d.Pool.Exec(ctx, `INSERT INTO alerts (id, kind, severity, node_id, message)
		SELECT gen_random_uuid(), 'node_offline', 'critical', n.id, 'node ' || n.hostname || ' stopped sending heartbeats'
		FROM vpn_nodes n
		WHERE n.status = 'active' AND (n.last_heartbeat_at IS NULL OR n.last_heartbeat_at < now() - make_interval(secs => $1))
		ON CONFLICT (kind, node_id) WHERE resolved_at IS NULL DO NOTHING`, d.NodeOfflineAfter.Seconds())
	return err
}

func (d Deps) subscriptions(ctx context.Context) error {
	if _, err := d.Billing.RenewSandbox(ctx); err != nil {
		return err
	}
	// Cancelled at period end, or provider subscriptions lapsed beyond a 3-day grace period.
	rows, err := d.Pool.Query(ctx, `SELECT id FROM subscriptions WHERE status IN ('active','trialing','past_due') AND current_period_end IS NOT NULL
		AND ((cancel_at_period_end AND current_period_end < now()) OR current_period_end < now() - interval '3 days')`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := d.Billing.ExpireToFree(ctx, id, "expired"); err != nil {
			return err
		}
	}
	return nil
}

func (d Deps) idlePeers(ctx context.Context) error {
	var nodes []uuid.UUID
	err := store.WithTx(ctx, d.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE vpn_configurations SET revoked_at = now(), revoke_reason = 'idle'
			WHERE revoked_at IS NULL AND coalesce(last_handshake_at, created_at) < now() - make_interval(secs => $1)
			RETURNING node_id`, d.PeerIdleRevokeAfter.Seconds())
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		seen := map[uuid.UUID]bool{}
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				nodes = append(nodes, id)
			}
		}
		_, err = d.Peers.BumpNodes(ctx, tx, nodes)
		return err
	})
	if err == nil {
		d.Peers.Notify(ctx, nodes)
	}
	return err
}

func (d Deps) retention(ctx context.Context) error {
	stmts := []struct {
		sql string
		arg any
	}{
		{`DELETE FROM device_connections WHERE connected_at < now() - make_interval(secs => $1)`, d.ConnectionHistoryRetention.Seconds()},
		{`DELETE FROM security_events WHERE created_at < now() - make_interval(secs => $1)`, d.SecurityEventRetention.Seconds()},
		{`DELETE FROM sessions WHERE (revoked_at IS NOT NULL OR expires_at < now()) AND last_used_at < now() - make_interval(secs => $1)`, (30 * 24 * time.Hour).Seconds()},
		{`DELETE FROM email_tokens WHERE (used_at IS NOT NULL OR expires_at < now()) AND created_at < now() - make_interval(secs => $1)`, (7 * 24 * time.Hour).Seconds()},
		{`DELETE FROM webhook_events WHERE received_at < now() - make_interval(secs => $1)`, (30 * 24 * time.Hour).Seconds()},
		{`DELETE FROM vpn_configurations WHERE revoked_at < now() - make_interval(secs => $1)`, (30 * 24 * time.Hour).Seconds()},
		{`DELETE FROM alerts WHERE resolved_at < now() - make_interval(secs => $1)`, (90 * 24 * time.Hour).Seconds()},
		{`DELETE FROM traffic_statistics WHERE bucket_start < now() - make_interval(secs => $1)`, (400 * 24 * time.Hour).Seconds()},
		{`DELETE FROM notifications WHERE created_at < now() - make_interval(secs => $1)`, (180 * 24 * time.Hour).Seconds()},
	}
	for _, s := range stmts {
		if _, err := d.Pool.Exec(ctx, s.sql, s.arg); err != nil {
			return err
		}
	}
	// Audit log retention needs the explicit session flag checked by its trigger.
	return store.WithTx(ctx, d.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL patrik.audit_retention = 'on'`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM audit_logs WHERE created_at < now() - make_interval(secs => $1)`, d.AuditLogRetention.Seconds())
		return err
	})
}

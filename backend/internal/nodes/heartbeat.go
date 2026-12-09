package nodes

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/entitlements"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

// PeerStat is a cumulative per-peer counter reported by the node.
type PeerStat struct {
	PublicKey     string     `json:"public_key"`
	RxBytes       int64      `json:"rx_bytes"`
	TxBytes       int64      `json:"tx_bytes"`
	LastHandshake *time.Time `json:"last_handshake"`
}

// Heartbeat is the periodic node report.
type Heartbeat struct {
	AgentVersion string     `json:"agent_version"`
	LoadPercent  float64    `json:"load_percent"`
	CPUPercent   float64    `json:"cpu_percent"`
	MemPercent   float64    `json:"mem_percent"`
	Peers        []PeerStat `json:"peers"`
}

const (
	activeHandshakeWindow = 3 * time.Minute
	highLoadOpen          = 90
	highLoadResolve       = 80
)

func (h *Handler) heartbeat(w http.ResponseWriter, r *http.Request) {
	var hb Heartbeat
	if err := httpx.DecodeJSON(w, r, &hb); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	for _, f := range []float64{hb.LoadPercent, hb.CPUPercent, hb.MemPercent} {
		v.Check(f >= 0 && f <= 100, "load_percent", "percentages must be within 0..100")
	}
	v.Check(len(hb.Peers) <= 100_000, "peers", "too many peers")
	v.Check(len(hb.AgentVersion) <= 32, "agent_version", "too long")
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	bump, err := ProcessHeartbeat(r.Context(), h.Pool, h.Peers, nodeID(r), hb, time.Now())
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Peers.Notify(r.Context(), bump)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"next_heartbeat_seconds": 15})
}

type peerDelta struct {
	configID uuid.UUID
	userID   uuid.UUID
	rx, tx   int64
}

// ProcessHeartbeat records node health, hourly traffic and per-user monthly
// usage. It returns nodes that must re-sync because a user crossed the data
// limit. Only byte counts are processed; no destinations are known or stored.
func ProcessHeartbeat(ctx context.Context, pool interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}, peers interface {
	BumpUserNodes(ctx context.Context, tx store.DBTX, userID uuid.UUID) ([]uuid.UUID, error)
}, id uuid.UUID, hb Heartbeat, now time.Time) ([]uuid.UUID, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	byKey := make(map[string]PeerStat, len(hb.Peers))
	keys := make([]string, 0, len(hb.Peers))
	active := 0
	for _, p := range hb.Peers {
		byKey[p.PublicKey] = p
		keys = append(keys, p.PublicKey)
		if p.LastHandshake != nil && now.Sub(*p.LastHandshake) < activeHandshakeWindow {
			active++
		}
	}
	rows, err := tx.Query(ctx, `SELECT c.id, d.user_id, c.wg_public_key, coalesce(pc.rx_bytes, 0), coalesce(pc.tx_bytes, 0)
		FROM vpn_configurations c JOIN devices d ON d.id = c.device_id
		LEFT JOIN peer_counters pc ON pc.config_id = c.id
		WHERE c.node_id = $1 AND c.revoked_at IS NULL AND c.wg_public_key = ANY($2)`, id, keys)
	if err != nil {
		return nil, err
	}
	var deltas []peerDelta
	for rows.Next() {
		var d peerDelta
		var key string
		var prevRx, prevTx int64
		if err := rows.Scan(&d.configID, &d.userID, &key, &prevRx, &prevTx); err != nil {
			rows.Close()
			return nil, err
		}
		cur := byKey[key]
		d.rx = counterDelta(prevRx, cur.RxBytes)
		d.tx = counterDelta(prevTx, cur.TxBytes)
		deltas = append(deltas, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var totalRx, totalTx int64
	perUser := map[uuid.UUID][2]int64{}
	batch := &pgx.Batch{}
	for _, d := range deltas {
		totalRx += d.rx
		totalTx += d.tx
		u := perUser[d.userID]
		perUser[d.userID] = [2]int64{u[0] + d.rx, u[1] + d.tx}
	}
	// Persist new counter checkpoints and handshake times.
	for _, p := range hb.Peers {
		batch.Queue(`INSERT INTO peer_counters (config_id, rx_bytes, tx_bytes, updated_at)
			SELECT id, $3, $4, now() FROM vpn_configurations WHERE node_id = $1 AND wg_public_key = $2 AND revoked_at IS NULL
			ON CONFLICT (config_id) DO UPDATE SET rx_bytes = EXCLUDED.rx_bytes, tx_bytes = EXCLUDED.tx_bytes, updated_at = now()`,
			id, p.PublicKey, p.RxBytes, p.TxBytes)
		if p.LastHandshake != nil {
			batch.Queue(`UPDATE vpn_configurations SET last_handshake_at = $3 WHERE node_id = $1 AND wg_public_key = $2 AND revoked_at IS NULL`,
				id, p.PublicKey, *p.LastHandshake)
		}
	}
	if batch.Len() > 0 {
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE vpn_nodes SET last_heartbeat_at = $2, agent_version = $3, load_percent = $4, cpu_percent = $5,
		mem_percent = $6, active_peers = $7, rx_bytes_total = rx_bytes_total + $8, tx_bytes_total = tx_bytes_total + $9, updated_at = now()
		WHERE id = $1`, id, now, hb.AgentVersion, hb.LoadPercent, hb.CPUPercent, hb.MemPercent, active, totalRx, totalTx); err != nil {
		return nil, err
	}
	bucket := now.UTC().Truncate(time.Hour)
	if _, err := tx.Exec(ctx, `INSERT INTO traffic_statistics (node_id, bucket_start, rx_bytes, tx_bytes, peak_peers) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (node_id, bucket_start) DO UPDATE SET rx_bytes = traffic_statistics.rx_bytes + EXCLUDED.rx_bytes,
		tx_bytes = traffic_statistics.tx_bytes + EXCLUDED.tx_bytes, peak_peers = greatest(traffic_statistics.peak_peers, EXCLUDED.peak_peers)`,
		id, bucket, totalRx, totalTx, active); err != nil {
		return nil, err
	}

	// Usage accounting and data-limit transitions.
	month := entitlements.MonthStart(now)
	var bumpNodes []uuid.UUID
	for userID, d := range perUser {
		if d[0] == 0 && d[1] == 0 {
			continue
		}
		var before, after int64
		var limit *int64
		if err := tx.QueryRow(ctx, `WITH up AS (
				INSERT INTO user_usage (user_id, period_start, rx_bytes, tx_bytes) VALUES ($1, $2, $3, $4)
				ON CONFLICT (user_id, period_start) DO UPDATE SET rx_bytes = user_usage.rx_bytes + EXCLUDED.rx_bytes,
				tx_bytes = user_usage.tx_bytes + EXCLUDED.tx_bytes RETURNING rx_bytes + tx_bytes AS total)
			SELECT (SELECT total FROM up) - $3 - $4, (SELECT total FROM up),
			       (SELECT p.monthly_data_limit_bytes FROM subscriptions s JOIN plans p ON p.id = s.plan_id
			        WHERE s.user_id = $1 AND s.status IN ('active','trialing','past_due') LIMIT 1)`,
			userID, month, d[0], d[1]).Scan(&before, &after, &limit); err != nil {
			return nil, err
		}
		if limit != nil && before < *limit && after >= *limit {
			ids, err := peers.BumpUserNodes(ctx, tx, userID)
			if err != nil {
				return nil, err
			}
			bumpNodes = append(bumpNodes, ids...)
		}
	}

	// Alerts: node is reporting again; open/resolve high-load alerts.
	if _, err := tx.Exec(ctx, `UPDATE alerts SET resolved_at = now() WHERE node_id = $1 AND kind = 'node_offline' AND resolved_at IS NULL`, id); err != nil {
		return nil, err
	}
	if hb.LoadPercent >= highLoadOpen {
		aid, _ := uuid.NewV7()
		if _, err := tx.Exec(ctx, `INSERT INTO alerts (id, kind, severity, node_id, message) VALUES ($1, 'node_high_load', 'warning', $2, $3)
			ON CONFLICT (kind, node_id) WHERE resolved_at IS NULL DO NOTHING`, aid, id, "node load above 90%"); err != nil {
			return nil, err
		}
	} else if hb.LoadPercent < highLoadResolve {
		if _, err := tx.Exec(ctx, `UPDATE alerts SET resolved_at = now() WHERE node_id = $1 AND kind = 'node_high_load' AND resolved_at IS NULL`, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return bumpNodes, nil
}

// counterDelta handles counter resets (peer re-added, node restart): when the
// new cumulative value is lower than the checkpoint, the new value itself is
// the traffic since the reset.
func counterDelta(prev, cur int64) int64 {
	if cur < 0 {
		return 0
	}
	if cur >= prev {
		return cur - prev
	}
	return cur
}

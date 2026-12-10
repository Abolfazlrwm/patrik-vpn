package admin

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/audit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

// overview returns only figures backed by stored data.
func (h *Handler) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var o struct {
		UsersTotal       int64 `json:"users_total"`
		UsersNew7d       int64 `json:"users_new_7d"`
		PremiumActive    int64 `json:"active_premium_subscriptions"`
		ActiveDevices    int64 `json:"active_devices"`
		DevicesSeen24h   int64 `json:"devices_seen_24h"`
		NodesOnline      int64 `json:"nodes_online"`
		NodesOffline     int64 `json:"nodes_offline"`
		NodesMaintenance int64 `json:"nodes_maintenance"`
		NodesPending     int64 `json:"nodes_pending"`
		ConnectedPeers   int64 `json:"connected_peers"`
		Traffic24hRx     int64 `json:"traffic_24h_rx_bytes"`
		Traffic24hTx     int64 `json:"traffic_24h_tx_bytes"`
		OpenTickets      int64 `json:"open_tickets"`
		FailedLogins24h  int64 `json:"failed_logins_24h"`
		OpenAlerts       int64 `json:"open_alerts"`
	}
	err := h.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM users WHERE status <> 'deleted'),
		(SELECT count(*) FROM users WHERE status <> 'deleted' AND created_at > now() - interval '7 days'),
		(SELECT count(*) FROM subscriptions s JOIN plans p ON p.id = s.plan_id WHERE s.status IN ('active','trialing','past_due') AND p.tier = 'premium'),
		(SELECT count(*) FROM devices WHERE revoked_at IS NULL),
		(SELECT count(*) FROM devices WHERE revoked_at IS NULL AND last_seen_at > now() - interval '24 hours'),
		(SELECT count(*) FROM vpn_nodes WHERE status = 'active' AND last_heartbeat_at > now() - interval '90 seconds'),
		(SELECT count(*) FROM vpn_nodes WHERE status = 'active' AND (last_heartbeat_at IS NULL OR last_heartbeat_at <= now() - interval '90 seconds')),
		(SELECT count(*) FROM vpn_nodes WHERE status = 'maintenance'),
		(SELECT count(*) FROM vpn_nodes WHERE status = 'pending'),
		(SELECT coalesce(sum(active_peers), 0) FROM vpn_nodes WHERE status = 'active' AND last_heartbeat_at > now() - interval '90 seconds'),
		(SELECT coalesce(sum(rx_bytes), 0) FROM traffic_statistics WHERE bucket_start > now() - interval '24 hours'),
		(SELECT coalesce(sum(tx_bytes), 0) FROM traffic_statistics WHERE bucket_start > now() - interval '24 hours'),
		(SELECT count(*) FROM support_tickets WHERE status IN ('open','pending')),
		(SELECT count(*) FROM security_events WHERE kind IN ('login_failed','login_failed_unknown_account','mfa_failed') AND created_at > now() - interval '24 hours'),
		(SELECT count(*) FROM alerts WHERE resolved_at IS NULL)`).
		Scan(&o.UsersTotal, &o.UsersNew7d, &o.PremiumActive, &o.ActiveDevices, &o.DevicesSeen24h, &o.NodesOnline, &o.NodesOffline,
			&o.NodesMaintenance, &o.NodesPending, &o.ConnectedPeers, &o.Traffic24hRx, &o.Traffic24hTx, &o.OpenTickets, &o.FailedLogins24h, &o.OpenAlerts)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	alerts, err := h.loadAlerts(r, true, 10)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"overview": o, "recent_alerts": alerts, "generated_at": time.Now().UTC()})
}

func (h *Handler) loadAlerts(r *http.Request, openOnly bool, limit int) ([]map[string]any, error) {
	rows, err := h.Pool.Query(r.Context(), `SELECT a.id, a.kind, a.severity, a.message, a.node_id, n.hostname, a.created_at, a.resolved_at
		FROM alerts a LEFT JOIN vpn_nodes n ON n.id = a.node_id WHERE (NOT $1 OR a.resolved_at IS NULL) ORDER BY a.created_at DESC LIMIT $2`, openOnly, limit)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, store.RowToJSONMap)
	return nonNil(list), err
}

func (h *Handler) alerts(w http.ResponseWriter, r *http.Request) {
	page := httpx.ParsePagination(r, 50, 200)
	list, err := h.loadAlerts(r, r.URL.Query().Get("open") == "true", page.Limit)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"alerts": list})
}

// traffic returns aggregated byte counts (never per-user, never destinations).
func (h *Handler) traffic(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	now := time.Now().UTC()
	from, to := now.Add(-7*24*time.Hour), now
	if v, err := time.Parse(time.RFC3339, q.Get("from")); err == nil {
		from = v
	}
	if v, err := time.Parse(time.RFC3339, q.Get("to")); err == nil {
		to = v
	}
	if !from.Before(to) || to.Sub(from) > 400*24*time.Hour {
		httpx.WriteError(w, r, httpx.BadRequest("invalid_range", "from must be before to and the range at most 400 days"))
		return
	}
	bucket := "hour"
	if q.Get("bucket") == "day" {
		bucket = "day"
	}
	var serverID *uuid.UUID
	if s := q.Get("server_id"); s != "" {
		id, err := uuid.Parse(s)
		if err != nil {
			httpx.WriteError(w, r, httpx.BadRequest("invalid_server_id", "server_id must be a UUID"))
			return
		}
		serverID = &id
	}
	ctx := r.Context()
	rows, err := h.Pool.Query(ctx, `SELECT date_trunc($1, t.bucket_start) AS bucket, sum(t.rx_bytes)::bigint AS rx_bytes, sum(t.tx_bytes)::bigint AS tx_bytes,
		max(t.peak_peers) AS peak_peers
		FROM traffic_statistics t JOIN vpn_nodes n ON n.id = t.node_id
		WHERE t.bucket_start >= $2 AND t.bucket_start < $3 AND ($4::uuid IS NULL OR n.server_id = $4)
		GROUP BY 1 ORDER BY 1`, bucket, from, to, serverID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	series, err := pgx.CollectRows(rows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	srows, err := h.Pool.Query(ctx, `SELECT s.id AS server_id, s.name, s.country_code, coalesce(sum(t.rx_bytes), 0)::bigint AS rx_bytes,
		coalesce(sum(t.tx_bytes), 0)::bigint AS tx_bytes, coalesce(max(t.peak_peers), 0) AS peak_peers,
		(SELECT coalesce(sum(capacity), 0) FROM vpn_nodes WHERE server_id = s.id AND status = 'active') AS capacity
		FROM vpn_servers s LEFT JOIN vpn_nodes n ON n.server_id = s.id
		LEFT JOIN traffic_statistics t ON t.node_id = n.id AND t.bucket_start >= $1 AND t.bucket_start < $2
		GROUP BY s.id ORDER BY 4 + 5 DESC`, from, to)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	perServer, err := pgx.CollectRows(srows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "bucket": bucket,
		"series": nonNil(series), "per_server": nonNil(perServer)})
}

func (h *Handler) auditLogs(w http.ResponseWriter, r *http.Request) {
	page := httpx.ParsePagination(r, 100, 500)
	q := r.URL.Query()
	where := []string{"true"}
	var args []any
	if a := q.Get("action"); a != "" && len(a) <= 64 {
		args = append(args, a+"%")
		where = append(where, "action LIKE "+placeholder(len(args)))
	}
	if a := q.Get("actor_id"); a != "" {
		if id, err := uuid.Parse(a); err == nil {
			args = append(args, id)
			where = append(where, "actor_id = "+placeholder(len(args)))
		}
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := h.Pool.Query(r.Context(), `SELECT id, actor_id, actor_email, actor_roles, action, target_type, target_id, metadata, ip_prefix, created_at
		FROM audit_logs WHERE `+strings.Join(where, " AND ")+` ORDER BY created_at DESC, id DESC LIMIT `+placeholder(len(args)-1)+` OFFSET `+placeholder(len(args)), args...)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"entries": nonNil(list)})
}

func (h *Handler) failedLogins(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := h.Pool.Query(ctx, `SELECT ip_prefix, count(*) AS failures, count(DISTINCT user_id) AS accounts, max(created_at) AS last_seen
		FROM security_events WHERE kind IN ('login_failed','login_failed_unknown_account','mfa_failed') AND created_at > now() - interval '24 hours'
		GROUP BY ip_prefix ORDER BY failures DESC LIMIT 50`)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	byPrefix, err := pgx.CollectRows(rows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	erows, err := h.Pool.Query(ctx, `SELECT se.id, se.kind, se.user_id, u.email, se.ip_prefix, se.user_agent, se.created_at
		FROM security_events se LEFT JOIN users u ON u.id = se.user_id
		WHERE se.kind IN ('login_failed','login_failed_unknown_account','mfa_failed','login_locked','refresh_token_reuse')
		ORDER BY se.created_at DESC LIMIT 100`)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	recent, err := pgx.CollectRows(erows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"by_ip_prefix": nonNil(byPrefix), "recent": nonNil(recent)})
}

func (h *Handler) staffSessions(w http.ResponseWriter, r *http.Request) {
	rows, err := h.Pool.Query(r.Context(), `SELECT s.id, u.email, s.client_kind, s.user_agent, s.ip_prefix, s.mfa_verified, s.created_at, s.last_used_at,
		coalesce(array(SELECT role_id FROM user_roles WHERE user_id = u.id ORDER BY role_id), '{}') AS roles
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.revoked_at IS NULL AND s.expires_at > now() AND EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = s.user_id)
		ORDER BY s.last_used_at DESC LIMIT 200`)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"sessions": nonNil(list)})
}

func (h *Handler) listFlags(w http.ResponseWriter, r *http.Request) {
	rows, err := h.Pool.Query(r.Context(), `SELECT key, enabled, description, rollout_percent, updated_at FROM feature_flags ORDER BY key`)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"flags": nonNil(list)})
}

var flagKeyRe = regexp.MustCompile(`^[a-z0-9_.]{2,64}$`)

func (h *Handler) setFlag(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	key := r.PathValue("key")
	if !flagKeyRe.MatchString(key) {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	var req struct {
		Enabled        bool   `json:"enabled"`
		RolloutPercent *int   `json:"rollout_percent"`
		Description    string `json:"description"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if req.RolloutPercent != nil && (*req.RolloutPercent < 0 || *req.RolloutPercent > 100) {
		httpx.WriteError(w, r, httpx.BadRequest("invalid_rollout", "rollout_percent must be 0..100"))
		return
	}
	ctx := r.Context()
	err := store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO feature_flags (key, enabled, description, rollout_percent, updated_by, updated_at)
			VALUES ($1, $2, $3, coalesce($4, 100), $5, now())
			ON CONFLICT (key) DO UPDATE SET enabled = EXCLUDED.enabled, rollout_percent = coalesce($4, feature_flags.rollout_percent),
			description = CASE WHEN $3 = '' THEN feature_flags.description ELSE $3 END, updated_by = $5, updated_at = now()`,
			key, req.Enabled, req.Description, req.RolloutPercent, p.UserID); err != nil {
			return err
		}
		return audit.Log(ctx, tx, "flag.set", "feature_flag", key, map[string]any{"enabled": req.Enabled, "rollout_percent": req.RolloutPercent})
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

// Package devices manages user devices: registration (with a client-generated
// WireGuard public key), naming, key rotation, revocation and status reports.
package devices

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/patrikvpn/patrik-vpn/backend/internal/audit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/entitlements"
	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
	"github.com/patrikvpn/patrik-vpn/backend/internal/vpn"
	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
)

// SessionManager is the subset of the auth service devices needs.
type SessionManager interface {
	EvictSession(id uuid.UUID)
	ReloadPrincipal(ctx context.Context, p *authn.Principal) (*authn.Principal, error)
}

// Device is the API representation of a device.
type Device struct {
	ID            uuid.UUID  `json:"id"`
	Name          string     `json:"name"`
	Platform      string     `json:"platform"`
	WGPublicKey   string     `json:"wg_public_key"`
	ClientVersion string     `json:"client_version"`
	CreatedAt     time.Time  `json:"created_at"`
	LastSeenAt    *time.Time `json:"last_seen_at"`
	KeyRotatedAt  *time.Time `json:"key_rotated_at"`
	ActiveConfigs int        `json:"active_configs"`
	Current       bool       `json:"current"`
}

var platforms = map[string]bool{"windows": true, "macos": true, "linux": true, "android": true, "ios": true, "other": true}

// Handler serves /v1/devices.
type Handler struct {
	Pool         *pgxpool.Pool
	Peers        *vpn.Peers
	Sessions     SessionManager
	ClientEvents *prometheus.CounterVec // aggregate client error/connection counters (no identifiers)
}

var limitDeviceWrite = ratelimit.Limit{Rate: 20, Period: time.Hour, Burst: 10}

// Register mounts routes.
func (h *Handler) Register(mux *http.ServeMux, g authn.Guard) {
	mux.Handle("GET /v1/devices", g.RequireUser(http.HandlerFunc(h.list)))
	mux.Handle("POST /v1/devices", authn.Chain(http.HandlerFunc(h.create), g.RequireUser, g.RateLimit("device-write", limitDeviceWrite)))
	mux.Handle("PATCH /v1/devices/{id}", g.RequireUser(http.HandlerFunc(h.rename)))
	mux.Handle("DELETE /v1/devices/{id}", g.RequireUser(http.HandlerFunc(h.revoke)))
	mux.Handle("POST /v1/devices/{id}/rotate-key", authn.Chain(http.HandlerFunc(h.rotate), g.RequireUser, g.RateLimit("device-write", limitDeviceWrite)))
	mux.Handle("POST /v1/devices/{id}/status", authn.Chain(http.HandlerFunc(h.status), g.RequireUser,
		g.RateLimit("device-status", ratelimit.Limit{Rate: 120, Period: time.Hour, Burst: 30})))
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	rows, err := h.Pool.Query(r.Context(), `SELECT d.id, d.name, d.platform, d.wg_public_key, d.client_version, d.created_at, d.last_seen_at, d.key_rotated_at,
		(SELECT count(*) FROM vpn_configurations c WHERE c.device_id = d.id AND c.revoked_at IS NULL)
		FROM devices d WHERE d.user_id = $1 AND d.revoked_at IS NULL ORDER BY d.created_at`, p.UserID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Device, error) {
		var d Device
		err := row.Scan(&d.ID, &d.Name, &d.Platform, &d.WGPublicKey, &d.ClientVersion, &d.CreatedAt, &d.LastSeenAt, &d.KeyRotatedAt, &d.ActiveConfigs)
		d.Current = p.DeviceID != nil && *p.DeviceID == d.ID
		return d, err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if list == nil {
		list = []Device{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"devices": list})
}

type createRequest struct {
	Name          string `json:"name"`
	Platform      string `json:"platform"`
	WGPublicKey   string `json:"wg_public_key"`
	ClientVersion string `json:"client_version"`
}

func validateName(v *httpx.Validator, name string) string {
	name = strings.TrimSpace(name)
	n := utf8.RuneCountInString(name)
	v.Check(n >= 1 && n <= 64, "name", "must be 1–64 characters")
	v.Check(!strings.ContainsAny(name, "\x00\r\n\t"), "name", "contains invalid characters")
	return name
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	var req createRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	req.Name = validateName(&v, req.Name)
	v.Check(platforms[req.Platform], "platform", "must be one of windows, macos, linux, android, ios, other")
	if err := vpnconfig.ValidateKey(req.WGPublicKey); err != nil {
		v.Check(false, "wg_public_key", err.Error())
	}
	v.Check(len(req.ClientVersion) <= 32, "client_version", "too long")
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	var dev Device
	err := store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		// Lock the user row so concurrent registrations cannot exceed the limit.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, p.UserID); err != nil {
			return err
		}
		ent, err := entitlements.ForUser(ctx, tx, p.UserID)
		if err != nil {
			return err
		}
		if ent.ActiveDevices >= ent.DeviceLimit {
			return httpx.NewError(http.StatusForbidden, "device_limit_reached",
				fmt.Sprintf("your plan allows %d device(s); remove one or upgrade", ent.DeviceLimit))
		}
		dev = Device{Name: req.Name, Platform: req.Platform, WGPublicKey: req.WGPublicKey, ClientVersion: req.ClientVersion}
		dev.ID, _ = uuid.NewV7()
		err = tx.QueryRow(ctx, `INSERT INTO devices (id, user_id, name, platform, wg_public_key, client_version, last_seen_at)
			VALUES ($1, $2, $3, $4, $5, $6, now()) RETURNING created_at, last_seen_at`,
			dev.ID, p.UserID, dev.Name, dev.Platform, dev.WGPublicKey, dev.ClientVersion).Scan(&dev.CreatedAt, &dev.LastSeenAt)
		if store.IsUniqueViolation(err, "devices_wg_key_active") {
			return httpx.Conflict("key_in_use", "this WireGuard key is already registered; generate a new key")
		}
		if err != nil {
			return err
		}
		// Native clients bind their session to the device they registered.
		if p.ClientKind == "desktop" || p.ClientKind == "android" || p.ClientKind == "cli" {
			if _, err := tx.Exec(ctx, `UPDATE sessions SET device_id = $2 WHERE id = $1`, p.SessionID, dev.ID); err != nil {
				return err
			}
			dev.Current = true
		}
		if err := notify.Create(ctx, tx, p.UserID, "device_added", "New device added",
			fmt.Sprintf("%s (%s) was added to your account.", dev.Name, dev.Platform), map[string]any{"device_id": dev.ID}); err != nil {
			return err
		}
		return audit.SecurityEvent(ctx, tx, &p.UserID, audit.EventDeviceAdded, map[string]any{"device_id": dev.ID, "platform": dev.Platform})
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Sessions.EvictSession(p.SessionID)
	httpx.WriteJSON(w, http.StatusCreated, dev)
}

func (h *Handler) owned(ctx context.Context, userID uuid.UUID, raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, httpx.ErrNotFound
	}
	var owner uuid.UUID
	err = h.Pool.QueryRow(ctx, `SELECT user_id FROM devices WHERE id = $1 AND revoked_at IS NULL`, id).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != userID) {
		return uuid.Nil, httpx.ErrNotFound
	}
	return id, err
}

func (h *Handler) rename(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	id, err := h.owned(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	req.Name = validateName(&v, req.Name)
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if _, err := h.Pool.Exec(r.Context(), `UPDATE devices SET name = $2 WHERE id = $1`, id, req.Name); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

// RevokeDevice revokes a device, its tunnel configurations and bound sessions.
// It is shared by the user endpoint and the admin API.
func RevokeDevice(ctx context.Context, pool *pgxpool.Pool, peers *vpn.Peers, sessions SessionManager, deviceID, userID uuid.UUID, reason string) error {
	var nodes, sessionIDs []uuid.UUID
	err := store.WithTx(ctx, pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE devices SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, deviceID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.ErrNotFound
		}
		if nodes, err = peers.RevokeDevice(ctx, tx, deviceID, reason); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE sessions SET revoked_at = now(), revoke_reason = 'device_revoked'
			WHERE device_id = $1 AND revoked_at IS NULL RETURNING id`, deviceID)
		if err != nil {
			return err
		}
		if sessionIDs, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
			return err
		}
		return audit.SecurityEvent(ctx, tx, &userID, audit.EventDeviceRevoked, map[string]any{"device_id": deviceID, "reason": reason})
	})
	if err != nil {
		return err
	}
	for _, s := range sessionIDs {
		sessions.EvictSession(s)
	}
	peers.Notify(ctx, nodes)
	return nil
}

func (h *Handler) revoke(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	id, err := h.owned(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := RevokeDevice(r.Context(), h.Pool, h.Peers, h.Sessions, id, p.UserID, "user_revoked"); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) rotate(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	ctx := r.Context()
	id, err := h.owned(ctx, p.UserID, r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if p.DeviceID == nil || *p.DeviceID != id {
		if fresh, err := h.Sessions.ReloadPrincipal(ctx, p); err != nil || fresh.DeviceID == nil || *fresh.DeviceID != id {
			httpx.WriteError(w, r, httpx.NewError(http.StatusForbidden, "device_not_bound", "only the device itself can rotate its key"))
			return
		}
	}
	var req struct {
		WGPublicKey string `json:"wg_public_key"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := vpnconfig.ValidateKey(req.WGPublicKey); err != nil {
		httpx.WriteError(w, r, &httpx.Error{Status: 422, Code: "validation_failed", Message: err.Error(), Fields: map[string]string{"wg_public_key": err.Error()}})
		return
	}
	var nodes []uuid.UUID
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE devices SET wg_public_key = $2, key_rotated_at = now() WHERE id = $1`, id, req.WGPublicKey)
		if store.IsUniqueViolation(err, "devices_wg_key_active") {
			return httpx.Conflict("key_in_use", "this WireGuard key is already registered")
		}
		if err != nil {
			return err
		}
		if nodes, err = h.Peers.RevokeDevice(ctx, tx, id, "key_rotated"); err != nil {
			return err
		}
		return audit.SecurityEvent(ctx, tx, &p.UserID, audit.EventDeviceKeyRotated, map[string]any{"device_id": id})
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Peers.Notify(ctx, nodes)
	httpx.NoContent(w)
}

type statusRequest struct {
	Event         string     `json:"event"` // connected | disconnected | error | heartbeat
	ServerID      *uuid.UUID `json:"server_id"`
	Protocol      string     `json:"protocol"`
	RxBytes       int64      `json:"rx_bytes"`
	TxBytes       int64      `json:"tx_bytes"`
	ErrorCode     string     `json:"error_code"`
	ClientVersion string     `json:"client_version"`
}

var statusEvents = map[string]bool{"connected": true, "disconnected": true, "error": true, "heartbeat": true}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	ctx := r.Context()
	id, err := h.owned(ctx, p.UserID, r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req statusRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	v.Check(statusEvents[req.Event], "event", "must be connected, disconnected, error or heartbeat")
	v.Check(len(req.ErrorCode) <= 64 && len(req.Protocol) <= 32 && len(req.ClientVersion) <= 32, "event", "field too long")
	v.Check(req.RxBytes >= 0 && req.TxBytes >= 0, "rx_bytes", "must be non-negative")
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if h.ClientEvents != nil {
		code := req.ErrorCode
		if req.Event != "error" || code == "" {
			code = "none"
		}
		h.ClientEvents.WithLabelValues(req.Event, sanitizeLabel(code)).Inc()
	}
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE devices SET last_seen_at = now(), client_version = CASE WHEN $2 = '' THEN client_version ELSE $2 END WHERE id = $1`,
			id, req.ClientVersion); err != nil {
			return err
		}
		var history bool
		if err := tx.QueryRow(ctx, `SELECT connection_history_enabled FROM user_profiles WHERE user_id = $1`, p.UserID).Scan(&history); err != nil {
			return store.NotFound(err)
		}
		if !history {
			return nil // user opted out: keep nothing beyond last_seen
		}
		switch req.Event {
		case "connected":
			cid, _ := uuid.NewV7()
			_, err := tx.Exec(ctx, `INSERT INTO device_connections (id, device_id, user_id, server_id, protocol_id, connected_at)
				VALUES ($1, $2, $3, (SELECT id FROM vpn_servers WHERE id = $4), $5, now())`, cid, id, p.UserID, req.ServerID, req.Protocol)
			return err
		case "disconnected", "error":
			_, err := tx.Exec(ctx, `UPDATE device_connections SET disconnected_at = now(), rx_bytes = $2, tx_bytes = $3, disconnect_reason = $4
				WHERE id = (SELECT id FROM device_connections WHERE device_id = $1 AND disconnected_at IS NULL ORDER BY connected_at DESC LIMIT 1)`,
				id, req.RxBytes, req.TxBytes, nonEmpty(req.ErrorCode, req.Event))
			return err
		}
		return nil
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func sanitizeLabel(s string) string {
	b := []byte(strings.ToLower(s))
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			b[i] = '_'
		}
	}
	if len(b) > 40 {
		b = b[:40]
	}
	return string(b)
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

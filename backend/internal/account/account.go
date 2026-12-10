// Package account serves the signed-in user's own data: profile, privacy
// preferences, sessions, security events, connection history, data export and
// account deletion.
package account

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/patrikvpn/patrik-vpn/backend/internal/audit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/entitlements"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
	"github.com/patrikvpn/patrik-vpn/backend/internal/vpn"
)

// AuthService is the subset of auth needed here.
type AuthService interface {
	VerifyPasswordFor(ctx context.Context, userID uuid.UUID, password string) error
	RevokeSessions(ctx context.Context, db store.DBTX, userID uuid.UUID, keep *uuid.UUID, reason string) error
	EvictSession(id uuid.UUID)
	EvictUser(id uuid.UUID)
}

// SubscriptionCanceller cancels paid subscriptions at the provider on deletion.
type SubscriptionCanceller interface {
	CancelImmediately(ctx context.Context, userID uuid.UUID) error
}

// Handler serves /v1/me.
type Handler struct {
	Pool    *pgxpool.Pool
	Auth    AuthService
	Peers   *vpn.Peers
	Billing SubscriptionCanceller
}

// Register mounts routes.
func (h *Handler) Register(mux *http.ServeMux, g authn.Guard) {
	mux.Handle("GET /v1/me", g.RequireUser(http.HandlerFunc(h.me)))
	mux.Handle("PATCH /v1/me/profile", g.RequireUser(http.HandlerFunc(h.updateProfile)))
	mux.Handle("PATCH /v1/me/privacy", g.RequireUser(http.HandlerFunc(h.updatePrivacy)))
	mux.Handle("GET /v1/me/sessions", g.RequireUser(http.HandlerFunc(h.sessions)))
	mux.Handle("DELETE /v1/me/sessions/{id}", g.RequireUser(http.HandlerFunc(h.revokeSession)))
	mux.Handle("POST /v1/me/sessions/revoke-others", g.RequireUser(http.HandlerFunc(h.revokeOthers)))
	mux.Handle("GET /v1/me/security-events", g.RequireUser(http.HandlerFunc(h.securityEvents)))
	mux.Handle("GET /v1/me/connections", g.RequireUser(http.HandlerFunc(h.connections)))
	mux.Handle("GET /v1/me/export", g.RequireUser(http.HandlerFunc(h.export)))
	mux.Handle("DELETE /v1/me", g.RequireUser(http.HandlerFunc(h.deleteAccount)))
}

// Profile is the account overview returned by GET /v1/me.
type Profile struct {
	ID                       uuid.UUID                  `json:"id"`
	Email                    string                     `json:"email"`
	EmailVerified            bool                       `json:"email_verified"`
	MFAEnabled               bool                       `json:"mfa_enabled"`
	Roles                    []string                   `json:"roles"`
	DisplayName              string                     `json:"display_name"`
	Locale                   string                     `json:"locale"`
	Timezone                 string                     `json:"timezone"`
	AnalyticsOptIn           bool                       `json:"analytics_opt_in"`
	MarketingOptIn           bool                       `json:"marketing_opt_in"`
	ConnectionHistoryEnabled bool                       `json:"connection_history_enabled"`
	CreatedAt                time.Time                  `json:"created_at"`
	Entitlements             *entitlements.Entitlements `json:"entitlements"`
	CurrentDeviceID          *uuid.UUID                 `json:"current_device_id"`
}

func (h *Handler) loadProfile(ctx context.Context, p *authn.Principal) (*Profile, error) {
	var pr Profile
	var verified *time.Time
	err := h.Pool.QueryRow(ctx, `SELECT u.id, u.email, u.email_verified_at, u.mfa_enabled, u.created_at,
		p.display_name, p.locale, p.timezone, p.analytics_opt_in, p.marketing_opt_in, p.connection_history_enabled
		FROM users u JOIN user_profiles p ON p.user_id = u.id WHERE u.id = $1`, p.UserID).
		Scan(&pr.ID, &pr.Email, &verified, &pr.MFAEnabled, &pr.CreatedAt, &pr.DisplayName, &pr.Locale, &pr.Timezone,
			&pr.AnalyticsOptIn, &pr.MarketingOptIn, &pr.ConnectionHistoryEnabled)
	if err != nil {
		return nil, store.NotFound(err)
	}
	pr.EmailVerified = verified != nil
	pr.Roles = p.Roles
	pr.CurrentDeviceID = p.DeviceID
	pr.Entitlements, err = entitlements.ForUser(ctx, h.Pool, p.UserID)
	return &pr, err
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	pr, err := h.loadProfile(r.Context(), authn.MustPrincipal(r))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, pr)
}

func (h *Handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	var req struct {
		DisplayName *string `json:"display_name"`
		Locale      *string `json:"locale"`
		Timezone    *string `json:"timezone"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	if req.DisplayName != nil {
		*req.DisplayName = strings.TrimSpace(*req.DisplayName)
		v.Check(utf8.RuneCountInString(*req.DisplayName) <= 80, "display_name", "at most 80 characters")
		v.Check(!strings.ContainsAny(*req.DisplayName, "<>\x00"), "display_name", "contains invalid characters")
	}
	if req.Locale != nil {
		v.Check(*req.Locale == "en" || *req.Locale == "fa", "locale", "must be en or fa")
	}
	if req.Timezone != nil {
		_, err := time.LoadLocation(*req.Timezone)
		v.Check(err == nil && len(*req.Timezone) <= 64, "timezone", "unknown IANA time zone")
	}
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	_, err := h.Pool.Exec(r.Context(), `UPDATE user_profiles SET
		display_name = coalesce($2, display_name), locale = coalesce($3, locale), timezone = coalesce($4, timezone), updated_at = now()
		WHERE user_id = $1`, p.UserID, req.DisplayName, req.Locale, req.Timezone)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.me(w, r)
}

func (h *Handler) updatePrivacy(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	var req struct {
		AnalyticsOptIn           *bool `json:"analytics_opt_in"`
		MarketingOptIn           *bool `json:"marketing_opt_in"`
		ConnectionHistoryEnabled *bool `json:"connection_history_enabled"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	err := store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE user_profiles SET analytics_opt_in = coalesce($2, analytics_opt_in),
			marketing_opt_in = coalesce($3, marketing_opt_in), connection_history_enabled = coalesce($4, connection_history_enabled), updated_at = now()
			WHERE user_id = $1`, p.UserID, req.AnalyticsOptIn, req.MarketingOptIn, req.ConnectionHistoryEnabled); err != nil {
			return err
		}
		if req.ConnectionHistoryEnabled != nil && !*req.ConnectionHistoryEnabled {
			// Turning history off also erases what was recorded.
			_, err := tx.Exec(ctx, `DELETE FROM device_connections WHERE user_id = $1`, p.UserID)
			return err
		}
		return nil
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.me(w, r)
}

type session struct {
	ID         uuid.UUID  `json:"id"`
	ClientKind string     `json:"client_kind"`
	DeviceID   *uuid.UUID `json:"device_id"`
	UserAgent  string     `json:"user_agent"`
	IPPrefix   string     `json:"ip_prefix"`
	MFA        bool       `json:"mfa"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt time.Time  `json:"last_used_at"`
	Current    bool       `json:"current"`
}

func (h *Handler) sessions(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	rows, err := h.Pool.Query(r.Context(), `SELECT id, client_kind, device_id, user_agent, ip_prefix, mfa_verified, created_at, last_used_at
		FROM sessions WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now() ORDER BY last_used_at DESC LIMIT 100`, p.UserID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (session, error) {
		var s session
		err := row.Scan(&s.ID, &s.ClientKind, &s.DeviceID, &s.UserAgent, &s.IPPrefix, &s.MFA, &s.CreatedAt, &s.LastUsedAt)
		s.Current = s.ID == p.SessionID
		return s, err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"sessions": nonNil(list)})
}

func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	tag, err := h.Pool.Exec(r.Context(), `UPDATE sessions SET revoked_at = now(), revoke_reason = 'user_revoked'
		WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`, id, p.UserID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	h.Auth.EvictSession(id)
	_ = audit.SecurityEvent(r.Context(), h.Pool, &p.UserID, audit.EventSessionRevoked, map[string]any{"session_id": id})
	httpx.NoContent(w)
}

func (h *Handler) revokeOthers(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	if err := h.Auth.RevokeSessions(r.Context(), h.Pool, p.UserID, &p.SessionID, "user_revoked_others"); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	_ = audit.SecurityEvent(r.Context(), h.Pool, &p.UserID, audit.EventSessionRevoked, map[string]any{"scope": "others"})
	httpx.NoContent(w)
}

// SecurityEvent is a user-visible security log entry.
type SecurityEvent struct {
	ID        int64           `json:"id"`
	Kind      string          `json:"kind"`
	IPPrefix  string          `json:"ip_prefix"`
	UserAgent string          `json:"user_agent"`
	Metadata  json.RawMessage `json:"metadata"`
	CreatedAt time.Time       `json:"created_at"`
}

// ListSecurityEvents is shared with the admin API.
func ListSecurityEvents(ctx context.Context, db store.DBTX, userID uuid.UUID, limit, offset int) ([]SecurityEvent, error) {
	rows, err := db.Query(ctx, `SELECT id, kind, ip_prefix, user_agent, metadata, created_at FROM security_events
		WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SecurityEvent, error) {
		var e SecurityEvent
		err := row.Scan(&e.ID, &e.Kind, &e.IPPrefix, &e.UserAgent, &e.Metadata, &e.CreatedAt)
		return e, err
	})
	return nonNil(list), err
}

func (h *Handler) securityEvents(w http.ResponseWriter, r *http.Request) {
	page := httpx.ParsePagination(r, 50, 200)
	list, err := ListSecurityEvents(r.Context(), h.Pool, authn.MustPrincipal(r).UserID, page.Limit, page.Offset)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"events": list})
}

type connection struct {
	ID               uuid.UUID  `json:"id"`
	DeviceID         uuid.UUID  `json:"device_id"`
	DeviceName       string     `json:"device_name"`
	ServerName       *string    `json:"server_name"`
	CountryCode      *string    `json:"country_code"`
	Protocol         *string    `json:"protocol"`
	ConnectedAt      time.Time  `json:"connected_at"`
	DisconnectedAt   *time.Time `json:"disconnected_at"`
	RxBytes          int64      `json:"rx_bytes"`
	TxBytes          int64      `json:"tx_bytes"`
	DisconnectReason *string    `json:"disconnect_reason"`
}

func (h *Handler) connections(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	page := httpx.ParsePagination(r, 50, 200)
	rows, err := h.Pool.Query(r.Context(), `SELECT c.id, c.device_id, d.name, s.name, s.country_code, c.protocol_id, c.connected_at,
		c.disconnected_at, c.rx_bytes, c.tx_bytes, c.disconnect_reason
		FROM device_connections c JOIN devices d ON d.id = c.device_id LEFT JOIN vpn_servers s ON s.id = c.server_id
		WHERE c.user_id = $1 ORDER BY c.connected_at DESC LIMIT $2 OFFSET $3`, p.UserID, page.Limit, page.Offset)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (connection, error) {
		var c connection
		err := row.Scan(&c.ID, &c.DeviceID, &c.DeviceName, &c.ServerName, &c.CountryCode, &c.Protocol, &c.ConnectedAt,
			&c.DisconnectedAt, &c.RxBytes, &c.TxBytes, &c.DisconnectReason)
		return c, err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"connections": nonNil(list)})
}

// export returns everything stored about the user (data portability).
func (h *Handler) export(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	ctx := r.Context()
	pr, err := h.loadProfile(ctx, p)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	collect := func(sql string) ([]map[string]any, error) {
		rows, err := h.Pool.Query(ctx, sql, p.UserID)
		if err != nil {
			return nil, err
		}
		out, err := pgx.CollectRows(rows, store.RowToJSONMap)
		return nonNil(out), err
	}
	result := map[string]any{"profile": pr, "exported_at": time.Now().UTC()}
	sections := map[string]string{
		"devices":         `SELECT id, name, platform, wg_public_key, client_version, created_at, last_seen_at, revoked_at FROM devices WHERE user_id = $1`,
		"sessions":        `SELECT id, client_kind, user_agent, ip_prefix, created_at, last_used_at, revoked_at FROM sessions WHERE user_id = $1`,
		"subscriptions":   `SELECT id, plan_id, status, provider, current_period_start, current_period_end, cancel_at_period_end, created_at FROM subscriptions WHERE user_id = $1`,
		"payments":        `SELECT id, provider, amount_cents, currency, status, created_at FROM payments WHERE user_id = $1`,
		"invoices":        `SELECT id, number, amount_cents, currency, status, issued_at FROM invoices WHERE user_id = $1`,
		"security_events": `SELECT kind, ip_prefix, user_agent, created_at FROM security_events WHERE user_id = $1`,
		"connections":     `SELECT device_id, server_id, protocol_id, connected_at, disconnected_at, rx_bytes, tx_bytes FROM device_connections WHERE user_id = $1`,
		"usage":           `SELECT period_start, rx_bytes, tx_bytes FROM user_usage WHERE user_id = $1`,
		"support_tickets": `SELECT t.number, t.subject, t.status, t.created_at, m.body, m.created_at AS message_at FROM support_tickets t
		                    LEFT JOIN support_messages m ON m.ticket_id = t.id AND NOT m.internal WHERE t.user_id = $1`,
		"notifications": `SELECT kind, title, body, created_at, read_at FROM notifications WHERE user_id = $1`,
	}
	for name, sql := range sections {
		if result[name], err = collect(sql); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	}
	w.Header().Set("Content-Disposition", `attachment; filename="patrik-vpn-export.json"`)
	httpx.WriteJSON(w, http.StatusOK, result)
}

// deleteAccount anonymizes the account immediately. Billing records required
// for accounting stay linked to the anonymized row.
func (h *Handler) deleteAccount(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	ctx := r.Context()
	var req struct {
		Password string `json:"password"`
		Confirm  string `json:"confirm"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if req.Confirm != "DELETE" {
		httpx.WriteError(w, r, httpx.BadRequest("confirmation_required", `set "confirm" to "DELETE"`))
		return
	}
	if p.IsStaff() {
		httpx.WriteError(w, r, httpx.NewError(http.StatusForbidden, "staff_account", "remove administrative roles before deleting this account"))
		return
	}
	if err := h.Auth.VerifyPasswordFor(ctx, p.UserID, req.Password); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if h.Billing != nil {
		if err := h.Billing.CancelImmediately(ctx, p.UserID); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	}
	var nodes []uuid.UUID
	err := store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		var err error
		if nodes, err = h.Peers.RevokeUser(ctx, tx, p.UserID, "account_deleted"); err != nil {
			return err
		}
		stmts := []string{
			`UPDATE devices SET revoked_at = coalesce(revoked_at, now()), name = 'deleted' WHERE user_id = $1`,
			`UPDATE users SET email = 'deleted-' || id || '@deleted.invalid', password_hash = '!', status = 'deleted',
			   mfa_enabled = false, mfa_secret_enc = NULL, deleted_at = now(), updated_at = now() WHERE id = $1`,
			`UPDATE user_profiles SET display_name = '', analytics_opt_in = false, marketing_opt_in = false, connection_history_enabled = false WHERE user_id = $1`,
			`DELETE FROM device_connections WHERE user_id = $1`,
			`DELETE FROM notifications WHERE user_id = $1`,
			`DELETE FROM mfa_recovery_codes WHERE user_id = $1`,
			`DELETE FROM email_tokens WHERE user_id = $1`,
			`UPDATE subscriptions SET status = 'canceled', canceled_at = now(), updated_at = now() WHERE user_id = $1 AND status IN ('active','trialing','past_due')`,
		}
		for _, s := range stmts {
			if _, err := tx.Exec(ctx, s, p.UserID); err != nil {
				return err
			}
		}
		if err := h.Auth.RevokeSessions(ctx, tx, p.UserID, nil, "account_deleted"); err != nil {
			return err
		}
		return audit.SecurityEvent(ctx, tx, &p.UserID, audit.EventAccountDeleted, nil)
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Auth.EvictUser(p.UserID)
	h.Peers.Notify(ctx, nodes)
	httpx.NoContent(w)
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

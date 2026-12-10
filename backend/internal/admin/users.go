package admin

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/account"
	"github.com/patrikvpn/patrik-vpn/backend/internal/audit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/devices"
	"github.com/patrikvpn/patrik-vpn/backend/internal/entitlements"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

type userRow struct {
	ID            uuid.UUID  `json:"id"`
	Email         string     `json:"email"`
	Status        string     `json:"status"`
	EmailVerified bool       `json:"email_verified"`
	MFAEnabled    bool       `json:"mfa_enabled"`
	PlanID        *string    `json:"plan_id"`
	Devices       int        `json:"devices"`
	Roles         []string   `json:"roles"`
	CreatedAt     time.Time  `json:"created_at"`
	LastLoginAt   *time.Time `json:"last_login_at"`
}

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	page := httpx.ParsePagination(r, 50, 200)
	q := r.URL.Query()
	where := []string{"u.status <> 'deleted'"}
	var args []any
	if s := strings.TrimSpace(q.Get("query")); s != "" {
		if len(s) > 254 {
			httpx.WriteError(w, r, httpx.BadRequest("query_too_long", "query too long"))
			return
		}
		args = append(args, "%"+escapeLike(strings.ToLower(s))+"%")
		cond := "u.email LIKE " + placeholder(len(args)) + " ESCAPE '\\'"
		if id, err := uuid.Parse(s); err == nil {
			args = append(args, id)
			cond = "(" + cond + " OR u.id = " + placeholder(len(args)) + ")"
		}
		where = append(where, cond)
	}
	if s := q.Get("status"); s == "active" || s == "suspended" {
		args = append(args, s)
		where = append(where, "u.status = "+placeholder(len(args)))
	}
	if p := q.Get("plan"); p != "" {
		args = append(args, p)
		where = append(where, "sub.plan_id = "+placeholder(len(args)))
	}
	if q.Get("staff") == "true" {
		where = append(where, "EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = u.id)")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := h.Pool.Query(r.Context(), `SELECT u.id, u.email, u.status, u.email_verified_at IS NOT NULL, u.mfa_enabled, sub.plan_id,
		(SELECT count(*) FROM devices d WHERE d.user_id = u.id AND d.revoked_at IS NULL),
		coalesce(array(SELECT role_id FROM user_roles WHERE user_id = u.id ORDER BY role_id), '{}'), u.created_at,
		(SELECT max(created_at) FROM security_events se WHERE se.user_id = u.id AND se.kind = 'login_success')
		FROM users u LEFT JOIN subscriptions sub ON sub.user_id = u.id AND sub.status IN ('active','trialing','past_due')
		WHERE `+strings.Join(where, " AND ")+` ORDER BY u.created_at DESC LIMIT `+placeholder(len(args)-1)+` OFFSET `+placeholder(len(args)), args...)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (userRow, error) {
		var u userRow
		err := row.Scan(&u.ID, &u.Email, &u.Status, &u.EmailVerified, &u.MFAEnabled, &u.PlanID, &u.Devices, &u.Roles, &u.CreatedAt, &u.LastLoginAt)
		return u, err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"users": nonNil(list)})
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (h *Handler) getUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	var u userRow
	err = h.Pool.QueryRow(ctx, `SELECT u.id, u.email, u.status, u.email_verified_at IS NOT NULL, u.mfa_enabled, u.created_at,
		coalesce(array(SELECT role_id FROM user_roles WHERE user_id = u.id ORDER BY role_id), '{}')
		FROM users u WHERE u.id = $1`, id).Scan(&u.ID, &u.Email, &u.Status, &u.EmailVerified, &u.MFAEnabled, &u.CreatedAt, &u.Roles)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ent, err := entitlements.ForUser(ctx, h.Pool, id)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	devRows, err := h.Pool.Query(ctx, `SELECT id, name, platform, client_version, created_at, last_seen_at, revoked_at
		FROM devices WHERE user_id = $1 ORDER BY created_at DESC LIMIT 100`, id)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	devs, err := pgx.CollectRows(devRows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var activeSessions int
	_ = h.Pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now()`, id).Scan(&activeSessions)
	subRows, err := h.Pool.Query(ctx, `SELECT kind, from_plan, to_plan, created_at FROM subscription_events WHERE user_id = $1 ORDER BY created_at DESC LIMIT 20`, id)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	subHistory, err := pgx.CollectRows(subRows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"user": u, "entitlements": ent, "devices": nonNil(devs),
		"active_sessions": activeSessions, "subscription_history": nonNil(subHistory)})
}

func (h *Handler) suspend(suspend bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := authn.MustPrincipal(r)
		id, err := pathID(r)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if id == p.UserID {
			httpx.WriteError(w, r, httpx.BadRequest("self_action", "you cannot suspend your own account"))
			return
		}
		var req struct {
			Reason string `json:"reason"`
		}
		if r.ContentLength != 0 {
			if err := httpx.DecodeJSON(w, r, &req); err != nil {
				httpx.WriteError(w, r, err)
				return
			}
		}
		if len(req.Reason) > 500 {
			httpx.WriteError(w, r, httpx.BadRequest("reason_too_long", "reason must be at most 500 characters"))
			return
		}
		ctx := r.Context()
		from, to, kind, action := "suspended", "active", audit.EventAccountReactivated, "user.unsuspend"
		if suspend {
			from, to, kind, action = "active", "suspended", audit.EventAccountSuspended, "user.suspend"
		}
		var nodes []uuid.UUID
		err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
			var targetIsSuperAdmin bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_roles WHERE user_id = $1 AND role_id = 'super_admin')`, id).Scan(&targetIsSuperAdmin); err != nil {
				return err
			}
			if targetIsSuperAdmin && !p.HasRole("super_admin") {
				return httpx.ErrForbidden
			}
			tag, err := tx.Exec(ctx, `UPDATE users SET status = $3, updated_at = now() WHERE id = $1 AND status = $2`, id, from, to)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return httpx.Conflict("invalid_state", "user is not "+from)
			}
			if suspend {
				if err := h.Auth.RevokeSessions(ctx, tx, id, nil, "account_suspended"); err != nil {
					return err
				}
			}
			// The node peer filter excludes non-active users; re-sync their nodes.
			if nodes, err = h.Peers.BumpUserNodes(ctx, tx, id); err != nil {
				return err
			}
			if err := audit.SecurityEvent(ctx, tx, &id, kind, map[string]any{"by": p.UserID, "reason": req.Reason}); err != nil {
				return err
			}
			return audit.Log(ctx, tx, action, "user", id.String(), map[string]any{"reason": req.Reason})
		})
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		h.Auth.EvictUser(id)
		h.Peers.Notify(ctx, nodes)
		httpx.NoContent(w)
	}
}

func (h *Handler) setSubscription(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req struct {
		PlanID     string `json:"plan_id"`
		PeriodDays int    `json:"period_days"`
		Reason     string `json:"reason"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	v.Check(req.PlanID != "", "plan_id", "required")
	v.Check(req.PlanID == "free" || (req.PeriodDays >= 1 && req.PeriodDays <= 3660), "period_days", "must be 1..3660 for paid plans")
	v.Check(len(req.Reason) <= 500, "reason", "too long")
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	cur, err := h.Billing.Current(ctx, h.Pool, id, false)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		httpx.WriteError(w, r, err)
		return
	}
	if cur != nil && cur.Provider != "none" && cur.Provider != "manual" {
		httpx.WriteError(w, r, httpx.Conflict("provider_managed", "this subscription is managed by the payment provider; change it there"))
		return
	}
	if req.PlanID == "free" {
		if cur != nil && cur.PlanID != "free" {
			err = h.Billing.ExpireToFree(ctx, cur.ID, "admin_downgrade")
		}
	} else {
		start := time.Now()
		err = h.Billing.Activate(ctx, id, req.PlanID, "manual", "manual_"+uuid.NewString(), "", start, start.AddDate(0, 0, req.PeriodDays))
	}
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	_ = audit.Log(ctx, h.Pool, "user.subscription.set", "user", id.String(), map[string]any{"plan_id": req.PlanID, "period_days": req.PeriodDays, "reason": req.Reason})
	h.getUser(w, r)
}

var assignableRoles = []string{"super_admin", "admin", "support_agent", "infra_operator", "analyst"}

func (h *Handler) setRoles(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req struct {
		Roles []string `json:"roles"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	for _, role := range req.Roles {
		if !slices.Contains(assignableRoles, role) {
			httpx.WriteError(w, r, httpx.BadRequest("unknown_role", "unknown role "+role))
			return
		}
	}
	if id == p.UserID && !slices.Contains(req.Roles, "super_admin") {
		httpx.WriteError(w, r, httpx.BadRequest("self_lockout", "you cannot remove your own super_admin role"))
		return
	}
	ctx := r.Context()
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, id).Scan(&status); err != nil {
			return store.NotFound(err)
		}
		if status != "active" {
			return httpx.Conflict("invalid_state", "roles can only be granted to active accounts")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_roles WHERE user_id = $1`, id); err != nil {
			return err
		}
		for _, role := range req.Roles {
			if _, err := tx.Exec(ctx, `INSERT INTO user_roles (user_id, role_id, granted_by) VALUES ($1, $2, $3)`, id, role, p.UserID); err != nil {
				return err
			}
		}
		return audit.Log(ctx, tx, "user.roles.set", "user", id.String(), map[string]any{"roles": req.Roles})
	})
	if errors.Is(err, store.ErrNotFound) {
		err = httpx.ErrNotFound
	}
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.Auth.EvictUser(id)
	httpx.NoContent(w)
}

func (h *Handler) userSecurityEvents(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	page := httpx.ParsePagination(r, 100, 500)
	list, err := account.ListSecurityEvents(r.Context(), h.Pool, id, page.Limit, page.Offset)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"events": list})
}

func (h *Handler) revokeDevice(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	var owner uuid.UUID
	if err := h.Pool.QueryRow(ctx, `SELECT user_id FROM devices WHERE id = $1`, id).Scan(&owner); err != nil {
		httpx.WriteError(w, r, store.NotFoundAs(err, httpx.ErrNotFound))
		return
	}
	if err := devices.RevokeDevice(ctx, h.Pool, h.Peers, h.Auth, id, owner, "admin_revoked"); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	_ = audit.Log(ctx, h.Pool, "device.revoke", "device", id.String(), map[string]any{"user_id": owner})
	httpx.NoContent(w)
}

func (h *Handler) roles(w http.ResponseWriter, r *http.Request) {
	rows, err := h.Pool.Query(r.Context(), `SELECT r.id, r.description, coalesce(array(SELECT permission_id FROM role_permissions rp
		WHERE rp.role_id = r.id ORDER BY permission_id), '{}') AS permissions FROM roles r ORDER BY r.id`)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"roles": nonNil(list)})
}

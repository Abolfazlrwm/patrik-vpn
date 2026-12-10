package billing

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/entitlements"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

// Handler serves plans, subscriptions, billing history and webhooks.
type Handler struct {
	Svc *Service
}

var limitBilling = ratelimit.Limit{Rate: 20, Period: time.Hour, Burst: 10}

// Register mounts routes.
func (h *Handler) Register(mux *http.ServeMux, g authn.Guard) {
	mux.HandleFunc("GET /v1/plans", h.plans)
	mux.Handle("GET /v1/subscription", g.RequireUser(http.HandlerFunc(h.subscription)))
	mux.Handle("POST /v1/subscription/checkout", authn.Chain(http.HandlerFunc(h.checkout), g.RequireUser, g.RateLimit("billing", limitBilling)))
	mux.Handle("POST /v1/subscription/change", authn.Chain(http.HandlerFunc(h.change), g.RequireUser, g.RateLimit("billing", limitBilling)))
	mux.Handle("POST /v1/subscription/cancel", authn.Chain(http.HandlerFunc(h.cancel(true)), g.RequireUser, g.RateLimit("billing", limitBilling)))
	mux.Handle("POST /v1/subscription/resume", authn.Chain(http.HandlerFunc(h.cancel(false)), g.RequireUser, g.RateLimit("billing", limitBilling)))
	mux.Handle("GET /v1/billing/invoices", g.RequireUser(http.HandlerFunc(h.invoices)))
	mux.Handle("GET /v1/billing/payments", g.RequireUser(http.HandlerFunc(h.payments)))
	mux.HandleFunc("POST /v1/webhooks/{provider}", h.webhook)
}

func (h *Handler) plans(w http.ResponseWriter, r *http.Request) {
	plans, err := h.Svc.Plans(r.Context())
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"plans": plans, "provider": h.Svc.Provider.Name()})
}

type historyEntry struct {
	Kind      string    `json:"kind"`
	FromPlan  *string   `json:"from_plan"`
	ToPlan    *string   `json:"to_plan"`
	CreatedAt time.Time `json:"created_at"`
}

func (h *Handler) subscription(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	ctx := r.Context()
	cur, err := h.Svc.Current(ctx, h.Svc.Pool, p.UserID, false)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		httpx.WriteError(w, r, err)
		return
	}
	ent, err := entitlements.ForUser(ctx, h.Svc.Pool, p.UserID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := h.Svc.Pool.Query(ctx, `SELECT kind, from_plan, to_plan, created_at FROM subscription_events WHERE user_id = $1 ORDER BY created_at DESC LIMIT 50`, p.UserID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	history, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (historyEntry, error) {
		var e historyEntry
		err := row.Scan(&e.Kind, &e.FromPlan, &e.ToPlan, &e.CreatedAt)
		return e, err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if history == nil {
		history = []historyEntry{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"subscription": cur, "entitlements": ent, "history": history})
}

func (h *Handler) checkout(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	var req struct {
		PlanID string `json:"plan_id"`
		Locale string `json:"locale"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if req.Locale != "fa" {
		req.Locale = "en"
	}
	res, err := h.Svc.Checkout(r.Context(), p.UserID, p.Email, req.PlanID, req.Locale)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) change(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlanID string `json:"plan_id"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	sub, err := h.Svc.ChangePlan(r.Context(), authn.MustPrincipal(r).UserID, req.PlanID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"subscription": sub})
}

func (h *Handler) cancel(cancel bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sub, err := h.Svc.SetCancel(r.Context(), authn.MustPrincipal(r).UserID, cancel)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"subscription": sub})
	}
}

func (h *Handler) invoices(w http.ResponseWriter, r *http.Request) {
	page := httpx.ParsePagination(r, 50, 200)
	rows, err := h.Svc.Pool.Query(r.Context(), `SELECT id, number, amount_cents, currency, status, period_start, period_end, hosted_url, issued_at
		FROM invoices WHERE user_id = $1 ORDER BY issued_at DESC LIMIT $2 OFFSET $3`, authn.MustPrincipal(r).UserID, page.Limit, page.Offset)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if list == nil {
		list = []map[string]any{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"invoices": list})
}

func (h *Handler) payments(w http.ResponseWriter, r *http.Request) {
	page := httpx.ParsePagination(r, 50, 200)
	rows, err := h.Svc.Pool.Query(r.Context(), `SELECT id, provider, amount_cents, currency, status, created_at
		FROM payments WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`, authn.MustPrincipal(r).UserID, page.Limit, page.Offset)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, store.RowToJSONMap)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if list == nil {
		list = []map[string]any{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"payments": list})
}

func (h *Handler) webhook(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("provider") != h.Svc.Provider.Name() {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	payload, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		httpx.WriteError(w, r, httpx.BadRequest("invalid_body", "could not read body"))
		return
	}
	ev, err := h.Svc.Provider.ParseWebhook(payload, r.Header)
	if errors.Is(err, errUnsupportedEvent) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	if err != nil {
		slog.WarnContext(r.Context(), "rejected webhook", "err", err)
		httpx.WriteError(w, r, httpx.BadRequest("invalid_webhook", "webhook verification failed"))
		return
	}
	// Idempotency: providers retry deliveries.
	tag, err := h.Svc.Pool.Exec(r.Context(), `INSERT INTO webhook_events (provider, event_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, h.Svc.Provider.Name(), ev.ID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "duplicate"})
		return
	}
	if err := h.Svc.HandleEvent(r.Context(), ev); err != nil {
		// Allow the provider to retry: forget the event id.
		_, _ = h.Svc.Pool.Exec(r.Context(), `DELETE FROM webhook_events WHERE provider = $1 AND event_id = $2`, h.Svc.Provider.Name(), ev.ID)
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "processed"})
}

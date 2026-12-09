package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

// Notification is an in-app notification.
type Notification struct {
	ID        uuid.UUID       `json:"id"`
	Kind      string          `json:"kind"`
	Title     string          `json:"title"`
	Body      string          `json:"body"`
	Data      json.RawMessage `json:"data"`
	ReadAt    *time.Time      `json:"read_at"`
	CreatedAt time.Time       `json:"created_at"`
}

// Create inserts an in-app notification.
func Create(ctx context.Context, db store.DBTX, userID uuid.UUID, kind, title, body string, data map[string]any) error {
	raw, err := json.Marshal(data)
	if err != nil || data == nil {
		raw = []byte("{}")
	}
	id, _ := uuid.NewV7()
	_, err = db.Exec(ctx, `INSERT INTO notifications (id, user_id, kind, title, body, data) VALUES ($1,$2,$3,$4,$5,$6)`,
		id, userID, kind, title, body, raw)
	return err
}

// Handler serves /v1/me/notifications.
type Handler struct{ Pool *pgxpool.Pool }

// Register mounts routes.
func (h *Handler) Register(mux *http.ServeMux, g authn.Guard) {
	mux.Handle("GET /v1/me/notifications", g.RequireUser(http.HandlerFunc(h.list)))
	mux.Handle("POST /v1/me/notifications/{id}/read", g.RequireUser(http.HandlerFunc(h.markRead)))
	mux.Handle("POST /v1/me/notifications/read-all", g.RequireUser(http.HandlerFunc(h.markAllRead)))
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	page := httpx.ParsePagination(r, 20, 100)
	rows, err := h.Pool.Query(r.Context(), `SELECT id, kind, title, body, data, read_at, created_at
		FROM notifications WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`, p.UserID, page.Limit, page.Offset)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Notification, error) {
		var n Notification
		err := row.Scan(&n.ID, &n.Kind, &n.Title, &n.Body, &n.Data, &n.ReadAt, &n.CreatedAt)
		return n, err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var unread int
	_ = h.Pool.QueryRow(r.Context(), `SELECT count(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`, p.UserID).Scan(&unread)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"notifications": nonNil(items), "unread": unread})
}

func (h *Handler) markRead(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	tag, err := h.Pool.Exec(r.Context(), `UPDATE notifications SET read_at = coalesce(read_at, now()) WHERE id = $1 AND user_id = $2`, id, p.UserID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) markAllRead(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	if _, err := h.Pool.Exec(r.Context(), `UPDATE notifications SET read_at = now() WHERE user_id = $1 AND read_at IS NULL`, p.UserID); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

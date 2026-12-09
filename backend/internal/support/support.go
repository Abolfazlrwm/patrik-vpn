// Package support implements customer support tickets for customers and staff.
package support

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/patrikvpn/patrik-vpn/backend/internal/audit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

// Ticket is a support ticket.
type Ticket struct {
	ID            uuid.UUID  `json:"id"`
	Number        int64      `json:"number"`
	UserID        uuid.UUID  `json:"user_id"`
	UserEmail     string     `json:"user_email,omitempty"`
	Subject       string     `json:"subject"`
	Status        string     `json:"status"`
	Priority      string     `json:"priority"`
	AssigneeID    *uuid.UUID `json:"assignee_id"`
	AssigneeEmail *string    `json:"assignee_email,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	ClosedAt      *time.Time `json:"closed_at"`
	Messages      []Message  `json:"messages,omitempty"`
}

// Message is a ticket message. Internal notes are never shown to customers.
type Message struct {
	ID         uuid.UUID `json:"id"`
	AuthorKind string    `json:"author_kind"`
	Body       string    `json:"body"`
	Internal   bool      `json:"internal"`
	CreatedAt  time.Time `json:"created_at"`
}

var (
	statuses   = map[string]bool{"open": true, "pending": true, "resolved": true, "closed": true}
	priorities = map[string]bool{"low": true, "normal": true, "high": true, "urgent": true}
)

// Handler serves customer and staff ticket routes.
type Handler struct {
	Pool *pgxpool.Pool
}

var limitTickets = ratelimit.Limit{Rate: 10, Period: time.Hour, Burst: 5}

// Register mounts routes.
func (h *Handler) Register(mux *http.ServeMux, g authn.Guard) {
	mux.Handle("GET /v1/support/tickets", g.RequireUser(http.HandlerFunc(h.listMine)))
	mux.Handle("POST /v1/support/tickets", authn.Chain(http.HandlerFunc(h.create), g.RequireUser, g.RateLimit("tickets", limitTickets)))
	mux.Handle("GET /v1/support/tickets/{id}", g.RequireUser(http.HandlerFunc(h.getMine)))
	mux.Handle("POST /v1/support/tickets/{id}/messages", authn.Chain(http.HandlerFunc(h.replyMine), g.RequireUser,
		g.RateLimit("ticket-msg", ratelimit.Limit{Rate: 60, Period: time.Hour, Burst: 10})))
	mux.Handle("POST /v1/support/tickets/{id}/close", g.RequireUser(http.HandlerFunc(h.closeMine)))

	mux.Handle("GET /v1/admin/tickets", g.RequirePermission("tickets.read")(http.HandlerFunc(h.adminList)))
	mux.Handle("GET /v1/admin/tickets/{id}", g.RequirePermission("tickets.read")(http.HandlerFunc(h.adminGet)))
	mux.Handle("PATCH /v1/admin/tickets/{id}", g.RequirePermission("tickets.write")(http.HandlerFunc(h.adminUpdate)))
	mux.Handle("POST /v1/admin/tickets/{id}/messages", g.RequirePermission("tickets.write")(http.HandlerFunc(h.adminReply)))
}

func validBody(v *httpx.Validator, body string) string {
	body = strings.TrimSpace(body)
	n := utf8.RuneCountInString(body)
	v.Check(n >= 1 && n <= 10000, "body", "must be 1–10000 characters")
	return body
}

const ticketCols = `t.id, t.number, t.user_id, u.email, t.subject, t.status, t.priority, t.assignee_id, a.email, t.created_at, t.updated_at, t.closed_at`

func scanTicket(row pgx.Row) (Ticket, error) {
	var t Ticket
	err := row.Scan(&t.ID, &t.Number, &t.UserID, &t.UserEmail, &t.Subject, &t.Status, &t.Priority, &t.AssigneeID, &t.AssigneeEmail,
		&t.CreatedAt, &t.UpdatedAt, &t.ClosedAt)
	return t, err
}

func (h *Handler) list(ctx context.Context, where string, args []any, limit, offset int) ([]Ticket, error) {
	args = append(args, limit, offset)
	n := len(args)
	rows, err := h.Pool.Query(ctx, `SELECT `+ticketCols+` FROM support_tickets t JOIN users u ON u.id = t.user_id
		LEFT JOIN users a ON a.id = t.assignee_id WHERE `+where+
		` ORDER BY CASE t.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'normal' THEN 2 ELSE 3 END, t.updated_at DESC
		LIMIT $`+itoa(n-1)+` OFFSET $`+itoa(n), args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Ticket, error) { return scanTicket(row) })
	if list == nil {
		list = []Ticket{}
	}
	return list, err
}

func (h *Handler) get(ctx context.Context, id uuid.UUID, includeInternal bool) (*Ticket, error) {
	t, err := scanTicket(h.Pool.QueryRow(ctx, `SELECT `+ticketCols+` FROM support_tickets t JOIN users u ON u.id = t.user_id
		LEFT JOIN users a ON a.id = t.assignee_id WHERE t.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := h.Pool.Query(ctx, `SELECT id, author_kind, body, internal, created_at FROM support_messages
		WHERE ticket_id = $1 AND (internal = false OR $2) ORDER BY created_at`, id, includeInternal)
	if err != nil {
		return nil, err
	}
	t.Messages, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Message, error) {
		var m Message
		err := row.Scan(&m.ID, &m.AuthorKind, &m.Body, &m.Internal, &m.CreatedAt)
		return m, err
	})
	if t.Messages == nil {
		t.Messages = []Message{}
	}
	return &t, err
}

func (h *Handler) addMessage(ctx context.Context, tx store.DBTX, ticketID uuid.UUID, author uuid.UUID, kind, body string, internal bool) error {
	id, _ := uuid.NewV7()
	_, err := tx.Exec(ctx, `INSERT INTO support_messages (id, ticket_id, author_id, author_kind, body, internal) VALUES ($1,$2,$3,$4,$5,$6)`,
		id, ticketID, author, kind, body, internal)
	return err
}

func (h *Handler) listMine(w http.ResponseWriter, r *http.Request) {
	page := httpx.ParsePagination(r, 50, 100)
	list, err := h.list(r.Context(), "t.user_id = $1", []any{authn.MustPrincipal(r).UserID}, page.Limit, page.Offset)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tickets": list})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	var req struct {
		Subject  string `json:"subject"`
		Body     string `json:"body"`
		Priority string `json:"priority"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	req.Subject = strings.TrimSpace(req.Subject)
	n := utf8.RuneCountInString(req.Subject)
	v.Check(n >= 3 && n <= 160, "subject", "must be 3–160 characters")
	req.Body = validBody(&v, req.Body)
	if req.Priority == "" {
		req.Priority = "normal"
	}
	v.Check(req.Priority == "low" || req.Priority == "normal" || req.Priority == "high", "priority", "must be low, normal or high")
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	id, _ := uuid.NewV7()
	err := store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO support_tickets (id, user_id, subject, priority) VALUES ($1,$2,$3,$4)`, id, p.UserID, req.Subject, req.Priority); err != nil {
			return err
		}
		return h.addMessage(ctx, tx, id, p.UserID, "customer", req.Body, false)
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	t, err := h.get(ctx, id, false)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, t)
}

func (h *Handler) mine(r *http.Request) (*Ticket, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return nil, httpx.ErrNotFound
	}
	t, err := h.get(r.Context(), id, false)
	if err != nil {
		return nil, err
	}
	if t.UserID != authn.MustPrincipal(r).UserID {
		return nil, httpx.ErrNotFound
	}
	return t, nil
}

func (h *Handler) getMine(w http.ResponseWriter, r *http.Request) {
	t, err := h.mine(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (h *Handler) replyMine(w http.ResponseWriter, r *http.Request) {
	t, err := h.mine(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if t.Status == "closed" {
		httpx.WriteError(w, r, httpx.Conflict("ticket_closed", "this ticket is closed; open a new one"))
		return
	}
	var req struct {
		Body string `json:"body"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	req.Body = validBody(&v, req.Body)
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		if err := h.addMessage(ctx, tx, t.ID, t.UserID, "customer", req.Body, false); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE support_tickets SET status = 'open', updated_at = now() WHERE id = $1`, t.ID)
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	t, _ = h.get(ctx, t.ID, false)
	httpx.WriteJSON(w, http.StatusCreated, t)
}

func (h *Handler) closeMine(w http.ResponseWriter, r *http.Request) {
	t, err := h.mine(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if _, err := h.Pool.Exec(r.Context(), `UPDATE support_tickets SET status = 'closed', closed_at = now(), updated_at = now() WHERE id = $1`, t.ID); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) adminList(w http.ResponseWriter, r *http.Request) {
	page := httpx.ParsePagination(r, 50, 200)
	q := r.URL.Query()
	where := "true"
	var args []any
	if s := q.Get("status"); statuses[s] {
		args = append(args, s)
		where += " AND t.status = $" + itoa(len(args))
	}
	if pr := q.Get("priority"); priorities[pr] {
		args = append(args, pr)
		where += " AND t.priority = $" + itoa(len(args))
	}
	if q.Get("assignee") == "me" {
		args = append(args, authn.MustPrincipal(r).UserID)
		where += " AND t.assignee_id = $" + itoa(len(args))
	}
	list, err := h.list(r.Context(), where, args, page.Limit, page.Offset)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tickets": list})
}

func (h *Handler) adminGet(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	t, err := h.get(r.Context(), id, true)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (h *Handler) adminUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	var req struct {
		Status     *string    `json:"status"`
		Priority   *string    `json:"priority"`
		AssigneeID *uuid.UUID `json:"assignee_id"`
		Unassign   bool       `json:"unassign"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	if req.Status != nil {
		v.Check(statuses[*req.Status], "status", "invalid status")
	}
	if req.Priority != nil {
		v.Check(priorities[*req.Priority], "priority", "invalid priority")
	}
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	if req.AssigneeID != nil {
		var staff bool
		if err := h.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_roles ur JOIN role_permissions rp ON rp.role_id = ur.role_id
			WHERE ur.user_id = $1 AND rp.permission_id = 'tickets.write')`, *req.AssigneeID).Scan(&staff); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if !staff {
			httpx.WriteError(w, r, httpx.BadRequest("invalid_assignee", "assignee must be a staff member who can handle tickets"))
			return
		}
	}
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE support_tickets SET status = coalesce($2, status), priority = coalesce($3, priority),
			assignee_id = CASE WHEN $5 THEN NULL ELSE coalesce($4, assignee_id) END,
			closed_at = CASE WHEN coalesce($2, status) = 'closed' THEN coalesce(closed_at, now()) ELSE NULL END, updated_at = now()
			WHERE id = $1`, id, req.Status, req.Priority, req.AssigneeID, req.Unassign)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.ErrNotFound
		}
		return audit.Log(ctx, tx, "ticket.update", "ticket", id.String(), map[string]any{"status": req.Status, "priority": req.Priority, "assignee": req.AssigneeID})
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.adminGet(w, r)
}

func (h *Handler) adminReply(w http.ResponseWriter, r *http.Request) {
	p := authn.MustPrincipal(r)
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	var req struct {
		Body     string `json:"body"`
		Internal bool   `json:"internal"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var v httpx.Validator
	req.Body = validBody(&v, req.Body)
	if err := v.Err(); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	t, err := h.get(ctx, id, false)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	err = store.WithTx(ctx, h.Pool, func(tx pgx.Tx) error {
		if err := h.addMessage(ctx, tx, id, p.UserID, "staff", req.Body, req.Internal); err != nil {
			return err
		}
		if !req.Internal {
			if _, err := tx.Exec(ctx, `UPDATE support_tickets SET status = CASE WHEN status = 'open' THEN 'pending' ELSE status END,
				assignee_id = coalesce(assignee_id, $2), updated_at = now() WHERE id = $1`, id, p.UserID); err != nil {
				return err
			}
			if err := notify.Create(ctx, tx, t.UserID, "support_reply", "Support replied", "There is a new reply on ticket #"+itoa(int(t.Number))+".",
				map[string]any{"ticket_id": id}); err != nil {
				return err
			}
		}
		return audit.Log(ctx, tx, "ticket.reply", "ticket", id.String(), map[string]any{"internal": req.Internal})
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.adminGet(w, r)
}

func itoa(n int) string { return strconv.Itoa(n) }

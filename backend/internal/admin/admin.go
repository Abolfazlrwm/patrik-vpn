// Package admin serves the role-protected administration API. Every mutating
// endpoint writes to the append-only audit log in the same transaction.
package admin

import (
	"context"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/billing"
	"github.com/patrikvpn/patrik-vpn/backend/internal/devices"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
	"github.com/patrikvpn/patrik-vpn/backend/internal/vpn"
)

// AuthService is the subset of auth used by admin endpoints.
type AuthService interface {
	devices.SessionManager
	RevokeSessions(ctx context.Context, db store.DBTX, userID uuid.UUID, keep *uuid.UUID, reason string) error
	EvictUser(id uuid.UUID)
}

// Handler serves /v1/admin/*.
type Handler struct {
	Pool    *pgxpool.Pool
	Auth    AuthService
	Peers   *vpn.Peers
	Catalog *vpn.Catalog
	Billing *billing.Service
	// AllowPrivateNodeIPs permits private/loopback node addresses. Only for local
	// labs and automated tests; configuration refuses it in production.
	AllowPrivateNodeIPs bool
}

// Register mounts routes.
func (h *Handler) Register(mux *http.ServeMux, g authn.Guard) {
	perm := func(p string, f http.HandlerFunc) http.Handler { return g.RequirePermission(p)(f) }

	mux.Handle("GET /v1/admin/overview", perm("overview.read", h.overview))
	mux.Handle("GET /v1/admin/alerts", perm("overview.read", h.alerts))

	mux.Handle("GET /v1/admin/users", perm("users.read", h.listUsers))
	mux.Handle("GET /v1/admin/users/{id}", perm("users.read", h.getUser))
	mux.Handle("POST /v1/admin/users/{id}/suspend", perm("users.write", h.suspend(true)))
	mux.Handle("POST /v1/admin/users/{id}/unsuspend", perm("users.write", h.suspend(false)))
	mux.Handle("PUT /v1/admin/users/{id}/subscription", perm("users.write", h.setSubscription))
	mux.Handle("PUT /v1/admin/users/{id}/roles", perm("users.roles", h.setRoles))
	mux.Handle("GET /v1/admin/users/{id}/security-events", perm("security.read", h.userSecurityEvents))
	mux.Handle("DELETE /v1/admin/devices/{id}", perm("devices.revoke", h.revokeDevice))
	mux.Handle("GET /v1/admin/roles", perm("users.read", h.roles))

	mux.Handle("GET /v1/admin/servers", perm("servers.read", h.listServers))
	mux.Handle("POST /v1/admin/servers", perm("servers.write", h.createServer))
	mux.Handle("PATCH /v1/admin/servers/{id}", perm("servers.write", h.updateServer))
	mux.Handle("DELETE /v1/admin/servers/{id}", perm("servers.write", h.deleteServer))
	mux.Handle("POST /v1/admin/servers/{id}/nodes", perm("servers.write", h.createNode))
	mux.Handle("PATCH /v1/admin/nodes/{id}", perm("servers.write", h.updateNode))
	mux.Handle("POST /v1/admin/nodes/{id}/enrollment", perm("servers.write", h.reenroll))
	mux.Handle("DELETE /v1/admin/nodes/{id}", perm("servers.write", h.deleteNode))

	mux.Handle("GET /v1/admin/traffic", perm("traffic.read", h.traffic))
	mux.Handle("GET /v1/admin/audit-logs", perm("audit.read", h.auditLogs))
	mux.Handle("GET /v1/admin/security/failed-logins", perm("security.read", h.failedLogins))
	mux.Handle("GET /v1/admin/security/sessions", perm("security.read", h.staffSessions))
	mux.Handle("GET /v1/admin/feature-flags", perm("flags.read", h.listFlags))
	mux.Handle("PUT /v1/admin/feature-flags/{key}", perm("flags.write", h.setFlag))
}

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, httpx.ErrNotFound
	}
	return id, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func placeholder(n int) string { return "$" + strconv.Itoa(n) }

// Package authn defines the authenticated principal, per-request metadata and
// the route guards shared by all HTTP handlers. It has no dependencies on the
// domain packages so every package can import it without cycles.
package authn

import (
	"context"
	"net/http"
	"net/netip"
	"slices"

	"github.com/google/uuid"

	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
)

// Principal is the authenticated caller.
type Principal struct {
	UserID      uuid.UUID
	SessionID   uuid.UUID
	Email       string
	Roles       []string
	Permissions map[string]struct{}
	MFA         bool
	ClientKind  string
	DeviceID    *uuid.UUID // session bound to a registered device (native clients)
}

// Can reports whether the principal holds a permission.
func (p *Principal) Can(perm string) bool {
	_, ok := p.Permissions[perm]
	return ok
}

// HasRole reports whether the principal holds a role.
func (p *Principal) HasRole(role string) bool { return slices.Contains(p.Roles, role) }

// IsStaff reports whether the principal holds any administrative role.
func (p *Principal) IsStaff() bool { return len(p.Roles) > 0 }

// Meta describes the request origin.
type Meta struct {
	RequestID string
	IP        netip.Addr
	IPPrefix  string
	UserAgent string
}

type principalKey struct{}
type metaKey struct{}

// WithPrincipal stores p in ctx.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// FromContext returns the principal, if authenticated.
func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(*Principal)
	return p, ok && p != nil
}

// MustPrincipal returns the principal; it must only be used behind RequireUser.
func MustPrincipal(r *http.Request) *Principal {
	p, ok := FromContext(r.Context())
	if !ok {
		panic("authn: handler mounted without authentication middleware")
	}
	return p
}

// WithMeta stores request metadata in ctx.
func WithMeta(ctx context.Context, m Meta) context.Context {
	return context.WithValue(ctx, metaKey{}, m)
}

// MetaFrom returns request metadata (zero value if absent).
func MetaFrom(ctx context.Context) Meta {
	m, _ := ctx.Value(metaKey{}).(Meta)
	return m
}

// Middleware wraps a handler.
type Middleware func(http.Handler) http.Handler

// Guard bundles the middlewares domain packages use to protect routes.
type Guard struct {
	// RequireUser rejects requests without a valid access token and live session.
	RequireUser Middleware
	// RequirePermission requires RequireUser plus an RBAC permission.
	RequirePermission func(perm string) Middleware
	// RateLimit limits requests per client IP (and per user when authenticated).
	RateLimit func(bucket string, l ratelimit.Limit) Middleware
}

// Chain applies middlewares in order (first is outermost).
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

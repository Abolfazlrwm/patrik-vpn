package auth

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
)

var errInvalidToken = httpx.NewError(http.StatusUnauthorized, "invalid_token", "access token is invalid or expired")

// Authenticate validates an access token and the live state of its session
// and user (revocation, suspension, permissions). Results are cached briefly.
func (s *Service) Authenticate(ctx context.Context, raw string) (*authn.Principal, error) {
	claims, err := s.issuer.Verify(raw)
	if err != nil {
		return nil, errInvalidToken
	}
	sid := uuid.MustParse(claims.SessionID)
	uid := uuid.MustParse(claims.Subject)
	if p := s.cache.get(sid); p != nil {
		if p.UserID != uid {
			return nil, errInvalidToken
		}
		return p, nil
	}
	p, err := s.loadPrincipal(ctx, sid, uid)
	if err != nil {
		return nil, err
	}
	s.cache.put(sid, p)
	return p, nil
}

// ReloadPrincipal bypasses the cache (used when a fresher view is required,
// e.g. right after a session was bound to a device on another replica).
func (s *Service) ReloadPrincipal(ctx context.Context, p *authn.Principal) (*authn.Principal, error) {
	fresh, err := s.loadPrincipal(ctx, p.SessionID, p.UserID)
	if err != nil {
		return nil, err
	}
	s.cache.put(p.SessionID, fresh)
	return fresh, nil
}

func (s *Service) loadPrincipal(ctx context.Context, sid, uid uuid.UUID) (*authn.Principal, error) {
	var (
		p        authn.Principal
		revoked  *time.Time
		expires  time.Time
		status   string
		perms    []string
		deviceID *uuid.UUID
	)
	err := s.pool.QueryRow(ctx, `SELECT s.user_id, s.client_kind, s.mfa_verified, s.revoked_at, s.expires_at, s.device_id,
			u.email, u.status,
			coalesce(array(SELECT role_id FROM user_roles WHERE user_id = u.id ORDER BY role_id), '{}'),
			coalesce(array(SELECT DISTINCT rp.permission_id FROM user_roles ur JOIN role_permissions rp ON rp.role_id = ur.role_id WHERE ur.user_id = u.id), '{}')
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id = $1`, sid).
		Scan(&p.UserID, &p.ClientKind, &p.MFA, &revoked, &expires, &deviceID, &p.Email, &status, &p.Roles, &perms)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errInvalidToken
	}
	if err != nil {
		return nil, err
	}
	if p.UserID != uid || revoked != nil || !expires.After(s.now()) {
		return nil, errInvalidToken
	}
	if status != "active" {
		return nil, httpx.NewError(http.StatusForbidden, "account_suspended", "this account is not active")
	}
	p.SessionID = sid
	p.DeviceID = deviceID
	p.Permissions = make(map[string]struct{}, len(perms))
	for _, perm := range perms {
		p.Permissions[perm] = struct{}{}
	}
	return &p, nil
}

// AdminRequiresMFA reports whether staff endpoints require an MFA session.
func (s *Service) AdminRequiresMFA() bool { return s.opts.AdminRequireMFA }

// sessionCache is a small TTL cache of authenticated principals keyed by session.
type sessionCache struct {
	mu      sync.RWMutex
	ttl     time.Duration
	entries map[uuid.UUID]cacheEntry
}

type cacheEntry struct {
	p   *authn.Principal
	exp time.Time
}

func newSessionCache(ttl time.Duration) *sessionCache {
	return &sessionCache{ttl: ttl, entries: map[uuid.UUID]cacheEntry{}}
}

func (c *sessionCache) get(sid uuid.UUID) *authn.Principal {
	c.mu.RLock()
	e, ok := c.entries[sid]
	c.mu.RUnlock()
	if !ok || time.Now().After(e.exp) {
		return nil
	}
	cp := *e.p
	return &cp
}

func (c *sessionCache) put(sid uuid.UUID, p *authn.Principal) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) > 100_000 {
		now := time.Now()
		for k, e := range c.entries {
			if now.After(e.exp) {
				delete(c.entries, k)
			}
		}
	}
	cp := *p
	c.entries[sid] = cacheEntry{p: &cp, exp: time.Now().Add(c.ttl)}
}

func (c *sessionCache) evict(sid uuid.UUID) {
	c.mu.Lock()
	delete(c.entries, sid)
	c.mu.Unlock()
}

func (c *sessionCache) evictUser(uid uuid.UUID) {
	c.mu.Lock()
	for k, e := range c.entries {
		if e.p.UserID == uid {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}

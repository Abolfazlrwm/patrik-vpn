// Package auth implements registration, login, MFA, session management and
// access-token authentication.
package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/patrikvpn/patrik-vpn/backend/internal/audit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/secretbox"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/tokens"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

// Client kinds.
var validClientKinds = map[string]bool{"web": true, "desktop": true, "android": true, "admin": true, "cli": true}

const (
	maxFailedLogins     = 5
	maxSessionLifetime  = 180 * 24 * time.Hour
	verifyEmailTTL      = 24 * time.Hour
	resetPasswordTTL    = time.Hour
	recoveryCodeCount   = 10
	sessionCacheTTL     = 10 * time.Second
	totpIssuer          = "PATRIK VPN"
	errCodeMFARequired  = "mfa_required"
	errCodeInvalidCreds = "invalid_credentials"
)

// Options configure the service.
type Options struct {
	RefreshTTL               time.Duration
	RequireEmailVerification bool
	AdminRequireMFA          bool
	WebBaseURL               string
}

// Service implements authentication use cases.
type Service struct {
	pool   *pgxpool.Pool
	issuer *TokenIssuer
	box    *secretbox.Box
	mailer notify.Mailer
	opts   Options
	params PasswordParams
	now    func() time.Time
	dummy  string
	cache  *sessionCache
}

// NewService wires the auth service.
func NewService(pool *pgxpool.Pool, issuer *TokenIssuer, box *secretbox.Box, mailer notify.Mailer, opts Options) *Service {
	dummy, _ := HashPassword("patrik-dummy-password-for-timing", DefaultPasswordParams)
	return &Service{pool: pool, issuer: issuer, box: box, mailer: mailer, opts: opts,
		params: DefaultPasswordParams, now: time.Now, dummy: dummy, cache: newSessionCache(sessionCacheTTL)}
}

// UserSummary is returned with authentication results.
type UserSummary struct {
	ID            uuid.UUID `json:"id"`
	Email         string    `json:"email"`
	EmailVerified bool      `json:"email_verified"`
	MFAEnabled    bool      `json:"mfa_enabled"`
	Roles         []string  `json:"roles"`
	Locale        string    `json:"locale"`
}

// Result is a successful authentication.
type Result struct {
	AccessToken    string      `json:"access_token"`
	TokenType      string      `json:"token_type"`
	ExpiresIn      int         `json:"expires_in"`
	RefreshToken   string      `json:"refresh_token,omitempty"`
	SessionID      uuid.UUID   `json:"session_id"`
	User           UserSummary `json:"user"`
	RefreshExpires time.Time   `json:"-"`
}

// NormalizeEmail lower-cases and trims an address.
func NormalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func validateEmail(e string) error {
	addr, err := mail.ParseAddress(e)
	if err != nil || addr.Address != e || len(e) > 254 || !strings.Contains(e[strings.LastIndex(e, "@"):], ".") {
		return &httpx.Error{Status: 422, Code: "validation_failed", Message: "invalid e-mail address",
			Fields: map[string]string{"email": "invalid e-mail address"}}
	}
	return nil
}

// RegisterInput is the registration request.
type RegisterInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Locale   string `json:"locale"`
	Client   string `json:"client"`
}

// Register creates an account with the free plan and signs the user in.
func (s *Service) Register(ctx context.Context, in RegisterInput) (*Result, error) {
	email := NormalizeEmail(in.Email)
	if err := validateEmail(email); err != nil {
		return nil, err
	}
	if err := ValidatePassword(in.Password, email); err != nil {
		return nil, err
	}
	if in.Locale == "" {
		in.Locale = "en"
	}
	if in.Locale != "en" && in.Locale != "fa" {
		return nil, httpx.BadRequest("invalid_locale", "locale must be en or fa")
	}
	if in.Client == "" {
		in.Client = "web"
	}
	if !validClientKinds[in.Client] || in.Client == "admin" {
		return nil, httpx.BadRequest("invalid_client", "unsupported client kind")
	}
	var signupEnabled bool
	if err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT enabled FROM feature_flags WHERE key = 'signup.enabled'), true)`).Scan(&signupEnabled); err != nil {
		return nil, err
	}
	if !signupEnabled {
		return nil, httpx.NewError(http.StatusForbidden, "signup_disabled", "registration is temporarily disabled")
	}
	hash, err := HashPassword(in.Password, s.params)
	if err != nil {
		return nil, err
	}
	userID, _ := uuid.NewV7()
	var res *Result
	var verifyToken string
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, password_hash) VALUES ($1, $2, $3)`, userID, email, hash); err != nil {
			if store.IsUniqueViolation(err, "users_email_key") {
				return httpx.Conflict("email_taken", "an account with this e-mail already exists")
			}
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO user_profiles (user_id, locale) VALUES ($1, $2)`, userID, in.Locale); err != nil {
			return err
		}
		subID, _ := uuid.NewV7()
		if _, err := tx.Exec(ctx, `INSERT INTO subscriptions (id, user_id, plan_id, status, current_period_start)
			VALUES ($1, $2, 'free', 'active', now())`, subID, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO subscription_events (subscription_id, user_id, kind, to_plan) VALUES ($1, $2, 'created', 'free')`, subID, userID); err != nil {
			return err
		}
		verifyToken, err = s.createEmailToken(ctx, tx, userID, "verify_email", verifyEmailTTL)
		if err != nil {
			return err
		}
		res, err = s.startSession(ctx, tx, userID, in.Client, nil, false)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.sendMail(ctx, notify.Render(in.Locale, notify.TplVerifyEmail, email, s.link(in.Locale, "verify-email", verifyToken)))
	return res, nil
}

// LoginInput is the login request.
type LoginInput struct {
	Email        string     `json:"email"`
	Password     string     `json:"password"`
	TOTPCode     string     `json:"totp_code"`
	RecoveryCode string     `json:"recovery_code"`
	Client       string     `json:"client"`
	DeviceID     *uuid.UUID `json:"device_id"`
}

type loginRow struct {
	id           uuid.UUID
	hash         string
	status       string
	mfaEnabled   bool
	mfaSecretEnc *string
	mfaLastStep  int64
	failed       int
	lockedUntil  *time.Time
}

// Login authenticates with password (+ MFA when enabled).
func (s *Service) Login(ctx context.Context, in LoginInput) (*Result, error) {
	email := NormalizeEmail(in.Email)
	if in.Client == "" {
		in.Client = "web"
	}
	if !validClientKinds[in.Client] {
		return nil, httpx.BadRequest("invalid_client", "unsupported client kind")
	}
	if email == "" || in.Password == "" || len(in.Password) > 1024 {
		return nil, httpx.NewError(http.StatusUnauthorized, errCodeInvalidCreds, "invalid e-mail or password")
	}
	var u loginRow
	err := s.pool.QueryRow(ctx, `SELECT id, password_hash, status, mfa_enabled, mfa_secret_enc, mfa_last_step, failed_login_count, locked_until
		FROM users WHERE email = $1`, email).Scan(&u.id, &u.hash, &u.status, &u.mfaEnabled, &u.mfaSecretEnc, &u.mfaLastStep, &u.failed, &u.lockedUntil)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && u.status == "deleted") {
		_, _, _ = VerifyPassword(in.Password, s.dummy, s.params) // equalize timing
		_ = audit.SecurityEvent(ctx, s.pool, nil, audit.EventUnknownAccountLogin, nil)
		return nil, httpx.NewError(http.StatusUnauthorized, errCodeInvalidCreds, "invalid e-mail or password")
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	if u.lockedUntil != nil && u.lockedUntil.After(now) {
		e := httpx.NewError(http.StatusTooManyRequests, "account_locked", "too many failed attempts; try again later")
		e.RetryAfter = int(u.lockedUntil.Sub(now).Seconds()) + 1
		return nil, e
	}
	ok, rehash, err := VerifyPassword(in.Password, u.hash, s.params)
	if err != nil {
		return nil, err
	}
	if !ok {
		s.recordFailure(ctx, u, audit.EventLoginFailed)
		return nil, httpx.NewError(http.StatusUnauthorized, errCodeInvalidCreds, "invalid e-mail or password")
	}
	if u.status == "suspended" {
		return nil, httpx.NewError(http.StatusForbidden, "account_suspended", "this account is suspended; contact support")
	}
	mfaUsed := false
	if u.mfaEnabled {
		if strings.TrimSpace(in.TOTPCode) == "" && strings.TrimSpace(in.RecoveryCode) == "" {
			return nil, httpx.NewError(http.StatusUnauthorized, errCodeMFARequired, "a two-factor authentication code is required")
		}
		if err := s.checkSecondFactor(ctx, u, in.TOTPCode, in.RecoveryCode); err != nil {
			return nil, err
		}
		mfaUsed = true
	}
	roles, err := s.roles(ctx, s.pool, u.id)
	if err != nil {
		return nil, err
	}
	if in.Client == "admin" {
		if len(roles) == 0 {
			s.recordFailure(ctx, u, audit.EventLoginFailed)
			return nil, httpx.NewError(http.StatusForbidden, "not_staff", "this account has no administrative access")
		}
		if s.opts.AdminRequireMFA && !mfaUsed {
			return nil, httpx.NewError(http.StatusForbidden, "mfa_setup_required", "administrative access requires two-factor authentication to be enabled")
		}
	}
	var res *Result
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET failed_login_count = 0, locked_until = NULL WHERE id = $1`, u.id); err != nil {
			return err
		}
		if rehash {
			if h, err := HashPassword(in.Password, s.params); err == nil {
				if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, u.id, h); err != nil {
					return err
				}
			}
		}
		var deviceID *uuid.UUID
		if in.DeviceID != nil {
			var owned bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM devices WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL)`,
				*in.DeviceID, u.id).Scan(&owned); err != nil {
				return err
			}
			if owned {
				deviceID = in.DeviceID
			}
		}
		var err error
		res, err = s.startSession(ctx, tx, u.id, in.Client, deviceID, mfaUsed)
		if err != nil {
			return err
		}
		return audit.SecurityEvent(ctx, tx, &u.id, audit.EventLoginSuccess, map[string]any{"client": in.Client, "mfa": mfaUsed})
	})
	return res, err
}

func (s *Service) recordFailure(ctx context.Context, u loginRow, kind string) {
	failed := u.failed + 1
	var lockedUntil *time.Time
	if failed >= maxFailedLogins {
		backoff := time.Minute << min(failed-maxFailedLogins, 6) // 1m .. 64m
		t := s.now().Add(min(backoff, time.Hour))
		lockedUntil = &t
	}
	if _, err := s.pool.Exec(ctx, `UPDATE users SET failed_login_count = $2, locked_until = coalesce($3, locked_until) WHERE id = $1`,
		u.id, failed, lockedUntil); err != nil {
		slog.ErrorContext(ctx, "record login failure", "err", err)
	}
	_ = audit.SecurityEvent(ctx, s.pool, &u.id, kind, map[string]any{"failed_count": failed})
	if lockedUntil != nil {
		_ = audit.SecurityEvent(ctx, s.pool, &u.id, audit.EventLoginLocked, map[string]any{"until": lockedUntil.UTC()})
	}
}

// startSession creates a session row and issues tokens.
func (s *Service) startSession(ctx context.Context, db store.DBTX, userID uuid.UUID, kind string, deviceID *uuid.UUID, mfa bool) (*Result, error) {
	meta := authn.MetaFrom(ctx)
	sid, _ := uuid.NewV7()
	refresh := tokens.New(tokens.PrefixRefresh)
	expires := s.now().Add(s.opts.RefreshTTL)
	if _, err := db.Exec(ctx, `INSERT INTO sessions (id, user_id, refresh_hash, client_kind, device_id, user_agent, ip_prefix, mfa_verified, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, sid, userID, tokens.Hash(refresh), kind, deviceID,
		truncate(meta.UserAgent, 256), meta.IPPrefix, mfa, expires); err != nil {
		return nil, err
	}
	return s.issue(ctx, db, userID, sid, kind, mfa, refresh, expires)
}

func (s *Service) issue(ctx context.Context, db store.DBTX, userID, sid uuid.UUID, kind string, mfa bool, refresh string, refreshExp time.Time) (*Result, error) {
	access, exp, err := s.issuer.Issue(userID, sid, kind, mfa)
	if err != nil {
		return nil, err
	}
	summary, err := s.summary(ctx, db, userID)
	if err != nil {
		return nil, err
	}
	return &Result{AccessToken: access, TokenType: "Bearer", ExpiresIn: int(time.Until(exp).Seconds()),
		RefreshToken: refresh, SessionID: sid, User: *summary, RefreshExpires: refreshExp}, nil
}

func (s *Service) summary(ctx context.Context, db store.DBTX, userID uuid.UUID) (*UserSummary, error) {
	var u UserSummary
	var verified *time.Time
	err := db.QueryRow(ctx, `SELECT u.id, u.email, u.email_verified_at, u.mfa_enabled, coalesce(p.locale, 'en')
		FROM users u LEFT JOIN user_profiles p ON p.user_id = u.id WHERE u.id = $1`, userID).Scan(&u.ID, &u.Email, &verified, &u.MFAEnabled, &u.Locale)
	if err != nil {
		return nil, store.NotFound(err)
	}
	u.EmailVerified = verified != nil
	u.Roles, err = s.roles(ctx, db, userID)
	return &u, err
}

func (s *Service) roles(ctx context.Context, db store.DBTX, userID uuid.UUID) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT role_id FROM user_roles WHERE user_id = $1 ORDER BY role_id`, userID)
	if err != nil {
		return nil, err
	}
	roles, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if roles == nil {
		roles = []string{}
	}
	return roles, err
}

// Refresh rotates a refresh token. Presenting an already-rotated token revokes
// the whole session (token theft detection).
func (s *Service) Refresh(ctx context.Context, refresh string) (*Result, error) {
	invalid := httpx.NewError(http.StatusUnauthorized, "invalid_refresh_token", "refresh token is invalid or expired")
	if !tokens.HasPrefix(refresh, tokens.PrefixRefresh) {
		return nil, invalid
	}
	h := tokens.Hash(refresh)
	var res *Result
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var (
			sid, userID uuid.UUID
			kind        string
			mfa         bool
			created     time.Time
			expires     time.Time
			revoked     *time.Time
			status      string
		)
		err := tx.QueryRow(ctx, `SELECT s.id, s.user_id, s.client_kind, s.mfa_verified, s.created_at, s.expires_at, s.revoked_at, u.status
			FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.refresh_hash = $1 FOR UPDATE OF s`, h).
			Scan(&sid, &userID, &kind, &mfa, &created, &expires, &revoked, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotCurrent
		}
		if err != nil {
			return err
		}
		now := s.now()
		if revoked != nil || !expires.After(now) || status != "active" {
			return invalid
		}
		newRefresh := tokens.New(tokens.PrefixRefresh)
		newExp := now.Add(s.opts.RefreshTTL)
		if hardStop := created.Add(maxSessionLifetime); newExp.After(hardStop) {
			newExp = hardStop
		}
		meta := authn.MetaFrom(ctx)
		if _, err := tx.Exec(ctx, `UPDATE sessions SET previous_refresh_hash = refresh_hash, refresh_hash = $2, last_used_at = now(),
			expires_at = $3, ip_prefix = $4 WHERE id = $1`, sid, tokens.Hash(newRefresh), newExp, meta.IPPrefix); err != nil {
			return err
		}
		res, err = s.issue(ctx, tx, userID, sid, kind, mfa, newRefresh, newExp)
		return err
	})
	if errors.Is(err, errNotCurrent) {
		// Not the current token. If it is the previous (already rotated) token,
		// someone replayed it: revoke the session in its own committed statement.
		var reusedSID, reusedUser uuid.UUID
		err2 := s.pool.QueryRow(ctx, `UPDATE sessions SET revoked_at = now(), revoke_reason = 'refresh_token_reuse'
			WHERE previous_refresh_hash = $1 AND revoked_at IS NULL RETURNING id, user_id`, h).Scan(&reusedSID, &reusedUser)
		if err2 == nil {
			s.cache.evict(reusedSID)
			_ = audit.SecurityEvent(ctx, s.pool, &reusedUser, audit.EventRefreshReuse, map[string]any{"session_id": reusedSID})
			return nil, httpx.NewError(http.StatusUnauthorized, "refresh_token_reused", "this session was revoked because a refresh token was reused")
		}
		return nil, invalid
	}
	return res, err
}

var errNotCurrent = errors.New("refresh token is not current")

// Logout revokes the given session.
func (s *Service) Logout(ctx context.Context, userID, sessionID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE sessions SET revoked_at = now(), revoke_reason = 'logout' WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`, sessionID, userID)
	s.cache.evict(sessionID)
	return err
}

// RevokeSessions revokes sessions of a user (all, or all except keep) and
// clears them from the authentication cache.
func (s *Service) RevokeSessions(ctx context.Context, db store.DBTX, userID uuid.UUID, keep *uuid.UUID, reason string) error {
	rows, err := db.Query(ctx, `UPDATE sessions SET revoked_at = now(), revoke_reason = $3
		WHERE user_id = $1 AND revoked_at IS NULL AND ($2::uuid IS NULL OR id <> $2) RETURNING id`, userID, keep, reason)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	for _, id := range ids {
		s.cache.evict(id)
	}
	return err
}

// EvictSession removes a session from the authentication cache.
func (s *Service) EvictSession(id uuid.UUID) { s.cache.evict(id) }

// EvictUser removes all cached sessions of a user (e.g. after suspension).
func (s *Service) EvictUser(userID uuid.UUID) { s.cache.evictUser(userID) }

func (s *Service) link(locale, path, token string) string {
	return s.opts.WebBaseURL + "/" + locale + "/" + path + "?token=" + token
}

func (s *Service) sendMail(ctx context.Context, m notify.Message) {
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if err := s.mailer.Send(sendCtx, m); err != nil {
		slog.ErrorContext(ctx, "send e-mail failed", "err", err, "subject", m.Subject)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

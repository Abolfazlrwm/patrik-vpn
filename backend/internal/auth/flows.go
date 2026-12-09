package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/audit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/tokens"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

var errBadEmailToken = httpx.BadRequest("invalid_token", "this link is invalid or has expired")

func (s *Service) createEmailToken(ctx context.Context, db store.DBTX, userID uuid.UUID, purpose string, ttl time.Duration) (string, error) {
	// Invalidate older unused tokens for the same purpose.
	if _, err := db.Exec(ctx, `UPDATE email_tokens SET used_at = now() WHERE user_id = $1 AND purpose = $2 AND used_at IS NULL`, userID, purpose); err != nil {
		return "", err
	}
	tok := tokens.New(tokens.PrefixEmail)
	id, _ := uuid.NewV7()
	_, err := db.Exec(ctx, `INSERT INTO email_tokens (id, user_id, purpose, token_hash, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		id, userID, purpose, tokens.Hash(tok), s.now().Add(ttl))
	return tok, err
}

// consumeEmailToken atomically marks a token used and returns its user.
func (s *Service) consumeEmailToken(ctx context.Context, db store.DBTX, token, purpose string) (uuid.UUID, error) {
	if !tokens.HasPrefix(token, tokens.PrefixEmail) {
		return uuid.Nil, errBadEmailToken
	}
	var userID uuid.UUID
	err := db.QueryRow(ctx, `UPDATE email_tokens SET used_at = now()
		WHERE token_hash = $1 AND purpose = $2 AND used_at IS NULL AND expires_at > now() RETURNING user_id`,
		tokens.Hash(token), purpose).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errBadEmailToken
	}
	return userID, err
}

// VerifyEmail confirms an e-mail address.
func (s *Service) VerifyEmail(ctx context.Context, token string) error {
	return store.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		userID, err := s.consumeEmailToken(ctx, tx, token, "verify_email")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET email_verified_at = coalesce(email_verified_at, now()), updated_at = now() WHERE id = $1`, userID); err != nil {
			return err
		}
		return audit.SecurityEvent(ctx, tx, &userID, audit.EventEmailVerified, nil)
	})
}

// ResendVerification sends a new verification e-mail.
func (s *Service) ResendVerification(ctx context.Context, userID uuid.UUID) error {
	var email, locale string
	var verified *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT u.email, u.email_verified_at, coalesce(p.locale,'en') FROM users u
		LEFT JOIN user_profiles p ON p.user_id = u.id WHERE u.id = $1`, userID).Scan(&email, &verified, &locale); err != nil {
		return store.NotFound(err)
	}
	if verified != nil {
		return httpx.Conflict("already_verified", "this e-mail address is already verified")
	}
	tok, err := s.createEmailToken(ctx, s.pool, userID, "verify_email", verifyEmailTTL)
	if err != nil {
		return err
	}
	s.sendMail(ctx, notify.Render(locale, notify.TplVerifyEmail, email, s.link(locale, "verify-email", tok)))
	return nil
}

// ForgotPassword sends a reset link if the account exists. It never reveals
// whether the address is registered.
func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	email = NormalizeEmail(email)
	var userID uuid.UUID
	var locale, status string
	err := s.pool.QueryRow(ctx, `SELECT u.id, coalesce(p.locale,'en'), u.status FROM users u
		LEFT JOIN user_profiles p ON p.user_id = u.id WHERE u.email = $1`, email).Scan(&userID, &locale, &status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "active") {
		return nil
	}
	if err != nil {
		return err
	}
	tok, err := s.createEmailToken(ctx, s.pool, userID, "reset_password", resetPasswordTTL)
	if err != nil {
		return err
	}
	_ = audit.SecurityEvent(ctx, s.pool, &userID, audit.EventPasswordResetReq, nil)
	s.sendMail(ctx, notify.Render(locale, notify.TplResetPassword, email, s.link(locale, "reset-password", tok)))
	return nil
}

// ResetPassword sets a new password using an e-mailed token and signs out
// every session.
func (s *Service) ResetPassword(ctx context.Context, token, newPassword string) error {
	var email, locale string
	err := store.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		userID, err := s.consumeEmailToken(ctx, tx, token, "reset_password")
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT u.email, coalesce(p.locale,'en') FROM users u LEFT JOIN user_profiles p ON p.user_id = u.id WHERE u.id = $1`,
			userID).Scan(&email, &locale); err != nil {
			return err
		}
		if err := ValidatePassword(newPassword, email); err != nil {
			return err
		}
		hash, err := HashPassword(newPassword, s.params)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2, failed_login_count = 0, locked_until = NULL, updated_at = now() WHERE id = $1`, userID, hash); err != nil {
			return err
		}
		if err := s.RevokeSessions(ctx, tx, userID, nil, "password_reset"); err != nil {
			return err
		}
		return audit.SecurityEvent(ctx, tx, &userID, audit.EventPasswordReset, nil)
	})
	if err != nil {
		return err
	}
	s.sendMail(ctx, notify.Render(locale, notify.TplPasswordChanged, email, s.opts.WebBaseURL+"/"+locale+"/forgot-password"))
	return nil
}

// ChangePassword changes the password of an authenticated user and signs out
// all other sessions.
func (s *Service) ChangePassword(ctx context.Context, userID, sessionID uuid.UUID, current, next string) error {
	var hash, email, locale string
	if err := s.pool.QueryRow(ctx, `SELECT u.password_hash, u.email, coalesce(p.locale,'en') FROM users u
		LEFT JOIN user_profiles p ON p.user_id = u.id WHERE u.id = $1`, userID).Scan(&hash, &email, &locale); err != nil {
		return store.NotFound(err)
	}
	ok, _, err := VerifyPassword(current, hash, s.params)
	if err != nil {
		return err
	}
	if !ok {
		return httpx.NewError(http.StatusUnauthorized, "invalid_password", "current password is incorrect")
	}
	if current == next {
		return httpx.BadRequest("password_unchanged", "new password must differ from the current password")
	}
	if err := ValidatePassword(next, email); err != nil {
		return err
	}
	newHash, err := HashPassword(next, s.params)
	if err != nil {
		return err
	}
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1`, userID, newHash); err != nil {
			return err
		}
		if err := s.RevokeSessions(ctx, tx, userID, &sessionID, "password_changed"); err != nil {
			return err
		}
		return audit.SecurityEvent(ctx, tx, &userID, audit.EventPasswordChanged, nil)
	})
	if err != nil {
		return err
	}
	s.sendMail(ctx, notify.Render(locale, notify.TplPasswordChanged, email, s.opts.WebBaseURL+"/"+locale+"/forgot-password"))
	return nil
}

// VerifyPasswordFor checks a user's password (used to confirm sensitive actions).
func (s *Service) VerifyPasswordFor(ctx context.Context, userID uuid.UUID, password string) error {
	var hash string
	if err := s.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&hash); err != nil {
		return store.NotFound(err)
	}
	ok, _, err := VerifyPassword(password, hash, s.params)
	if err != nil {
		return err
	}
	if !ok {
		return httpx.NewError(http.StatusUnauthorized, "invalid_password", "password is incorrect")
	}
	return nil
}

package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/audit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

var errInvalidMFA = httpx.NewError(http.StatusUnauthorized, "invalid_mfa_code", "the two-factor code is invalid")

func mfaAAD(userID uuid.UUID) []byte { return []byte("mfa:" + userID.String()) }

func recoveryHash(userID uuid.UUID, code string) []byte {
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	sum := sha256.Sum256([]byte(userID.String() + ":" + norm))
	return sum[:]
}

func newRecoveryCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	out := make([]byte, 0, 11)
	for i, c := range b {
		if i == 5 {
			out = append(out, '-')
		}
		out = append(out, alphabet[int(c)%len(alphabet)])
	}
	return string(out)
}

// checkSecondFactor validates a TOTP or recovery code during login and
// records failures towards the lockout counter.
func (s *Service) checkSecondFactor(ctx context.Context, u loginRow, totp, recovery string) error {
	if strings.TrimSpace(totp) != "" {
		if u.mfaSecretEnc == nil {
			return errInvalidMFA
		}
		secret, err := s.box.Open(*u.mfaSecretEnc, mfaAAD(u.id))
		if err != nil {
			return err
		}
		step, ok := VerifyTOTP(secret, totp, s.now(), u.mfaLastStep)
		if !ok {
			s.recordFailure(ctx, u, audit.EventMFAFailed)
			return errInvalidMFA
		}
		// Compare-and-set prevents concurrent replay of the same code.
		tag, err := s.pool.Exec(ctx, `UPDATE users SET mfa_last_step = $2 WHERE id = $1 AND mfa_last_step < $2`, u.id, step)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errInvalidMFA
		}
		return nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE mfa_recovery_codes SET used_at = now()
		WHERE id = (SELECT id FROM mfa_recovery_codes WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL LIMIT 1)`,
		u.id, recoveryHash(u.id, recovery))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		s.recordFailure(ctx, u, audit.EventMFAFailed)
		return errInvalidMFA
	}
	_ = audit.SecurityEvent(ctx, s.pool, &u.id, audit.EventRecoveryCodeUsed, nil)
	return nil
}

// MFASetup is returned when enrolling an authenticator.
type MFASetup struct {
	Secret     string `json:"secret"`
	OTPAuthURL string `json:"otpauth_url"`
}

// SetupMFA generates a pending TOTP secret (not active until confirmed).
func (s *Service) SetupMFA(ctx context.Context, userID uuid.UUID) (*MFASetup, error) {
	var email string
	var enabled bool
	if err := s.pool.QueryRow(ctx, `SELECT email, mfa_enabled FROM users WHERE id = $1`, userID).Scan(&email, &enabled); err != nil {
		return nil, store.NotFound(err)
	}
	if enabled {
		return nil, httpx.Conflict("mfa_already_enabled", "two-factor authentication is already enabled")
	}
	secret := NewTOTPSecret()
	sealed, err := s.box.Seal(secret, mfaAAD(userID))
	if err != nil {
		return nil, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE users SET mfa_secret_enc = $2, mfa_last_step = 0, updated_at = now() WHERE id = $1`, userID, sealed); err != nil {
		return nil, err
	}
	return &MFASetup{Secret: EncodeTOTPSecret(secret), OTPAuthURL: OTPAuthURL(totpIssuer, email, secret)}, nil
}

// EnableMFA confirms the pending secret with a valid code and returns one-time
// recovery codes (only shown once).
func (s *Service) EnableMFA(ctx context.Context, userID uuid.UUID, code string) ([]string, error) {
	var sealed *string
	var enabled bool
	var lastStep int64
	if err := s.pool.QueryRow(ctx, `SELECT mfa_secret_enc, mfa_enabled, mfa_last_step FROM users WHERE id = $1`, userID).Scan(&sealed, &enabled, &lastStep); err != nil {
		return nil, store.NotFound(err)
	}
	if enabled {
		return nil, httpx.Conflict("mfa_already_enabled", "two-factor authentication is already enabled")
	}
	if sealed == nil {
		return nil, httpx.BadRequest("mfa_not_setup", "start two-factor setup first")
	}
	secret, err := s.box.Open(*sealed, mfaAAD(userID))
	if err != nil {
		return nil, err
	}
	step, ok := VerifyTOTP(secret, code, s.now(), lastStep)
	if !ok {
		return nil, errInvalidMFA
	}
	codes := make([]string, recoveryCodeCount)
	err = store.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET mfa_enabled = true, mfa_last_step = $2, updated_at = now() WHERE id = $1`, userID, step); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = $1`, userID); err != nil {
			return err
		}
		for i := range codes {
			codes[i] = newRecoveryCode()
			id, _ := uuid.NewV7()
			if _, err := tx.Exec(ctx, `INSERT INTO mfa_recovery_codes (id, user_id, code_hash) VALUES ($1, $2, $3)`, id, userID, recoveryHash(userID, codes[i])); err != nil {
				return err
			}
		}
		return audit.SecurityEvent(ctx, tx, &userID, audit.EventMFAEnabled, nil)
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// DisableMFA turns MFA off after re-verifying the password and a second factor.
func (s *Service) DisableMFA(ctx context.Context, userID uuid.UUID, password, code string) error {
	if err := s.VerifyPasswordFor(ctx, userID, password); err != nil {
		return err
	}
	var u loginRow
	if err := s.pool.QueryRow(ctx, `SELECT id, mfa_enabled, mfa_secret_enc, mfa_last_step, failed_login_count FROM users WHERE id = $1`, userID).
		Scan(&u.id, &u.mfaEnabled, &u.mfaSecretEnc, &u.mfaLastStep, &u.failed); err != nil {
		return store.NotFound(err)
	}
	if !u.mfaEnabled {
		return httpx.Conflict("mfa_not_enabled", "two-factor authentication is not enabled")
	}
	totp, recovery := code, ""
	if strings.Contains(code, "-") || len(strings.TrimSpace(code)) > 6 {
		totp, recovery = "", code
	}
	if err := s.checkSecondFactor(ctx, u, totp, recovery); err != nil {
		return err
	}
	return store.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET mfa_enabled = false, mfa_secret_enc = NULL, mfa_last_step = 0, updated_at = now() WHERE id = $1`, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = $1`, userID); err != nil {
			return err
		}
		return audit.SecurityEvent(ctx, tx, &userID, audit.EventMFADisabled, nil)
	})
}

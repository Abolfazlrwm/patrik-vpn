// Package audit writes the append-only administrative audit log and account
// security events.
package audit

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/patrikvpn/patrik-vpn/backend/internal/authn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

// Security event kinds.
const (
	EventLoginSuccess        = "login_success"
	EventLoginFailed         = "login_failed"
	EventLoginLocked         = "login_locked"
	EventMFAEnabled          = "mfa_enabled"
	EventMFADisabled         = "mfa_disabled"
	EventMFAFailed           = "mfa_failed"
	EventRecoveryCodeUsed    = "recovery_code_used"
	EventPasswordChanged     = "password_changed"
	EventPasswordReset       = "password_reset"
	EventPasswordResetReq    = "password_reset_requested"
	EventSessionRevoked      = "session_revoked"
	EventRefreshReuse        = "refresh_token_reuse"
	EventEmailVerified       = "email_verified"
	EventDeviceAdded         = "device_added"
	EventDeviceRevoked       = "device_revoked"
	EventDeviceKeyRotated    = "device_key_rotated"
	EventAccountDeleted      = "account_deleted"
	EventAccountSuspended    = "account_suspended"
	EventAccountReactivated  = "account_reactivated"
	EventUnknownAccountLogin = "login_failed_unknown_account"
)

func marshal(m map[string]any) []byte {
	if len(m) == 0 {
		return []byte("{}")
	}
	b, err := json.Marshal(m)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// SecurityEvent records an account security event. userID may be nil for
// events not attributable to an account (e.g. unknown e-mail logins).
func SecurityEvent(ctx context.Context, db store.DBTX, userID *uuid.UUID, kind string, metadata map[string]any) error {
	meta := authn.MetaFrom(ctx)
	_, err := db.Exec(ctx, `INSERT INTO security_events (user_id, kind, ip_prefix, user_agent, metadata)
		VALUES ($1, $2, $3, $4, $5)`, userID, kind, meta.IPPrefix, truncate(meta.UserAgent, 256), marshal(metadata))
	return err
}

// Log records an administrative action performed by the principal in ctx.
func Log(ctx context.Context, db store.DBTX, action, targetType, targetID string, metadata map[string]any) error {
	meta := authn.MetaFrom(ctx)
	var actorID *uuid.UUID
	email := ""
	roles := []string{}
	if p, ok := authn.FromContext(ctx); ok {
		id := p.UserID
		actorID = &id
		email = p.Email
		roles = p.Roles
	}
	_, err := db.Exec(ctx, `INSERT INTO audit_logs (actor_id, actor_email, actor_roles, action, target_type, target_id, metadata, ip_prefix)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, actorID, email, roles, action, targetType, targetID, marshal(metadata), meta.IPPrefix)
	return err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/patrikvpn/patrik-vpn/backend/internal/auth"
)

func TestAuthLifecycle(t *testing.T) {
	e := newEnv(t, nil)
	u := e.register("Alice@Example.com", "desktop")
	if u.refresh == "" || u.access == "" {
		t.Fatal("native client must receive a refresh token")
	}
	e.expect(e.do("POST", "/v1/auth/register", "", map[string]any{"email": "alice@example.com", "password": "another fine passphrase", "client": "web"}), 409, "duplicate")
	r := e.expect(e.do("POST", "/v1/auth/register", "", map[string]any{"email": "bob@example.com", "password": "short"}), 422, "weak")
	if r.errCode() != "weak_password" {
		t.Fatalf("code %s", r.errCode())
	}
	e.expect(e.do("POST", "/v1/auth/register", "", map[string]any{"email": "not-an-email", "password": "a sufficiently long passphrase"}), 422, "bad email")
	e.expect(e.do("POST", "/v1/auth/register", "", map[string]any{"email": "x@y.co", "password": "a sufficiently long passphrase", "is_admin": true}), 400, "unknown field")

	me := e.expect(e.do("GET", "/v1/me", u.access, nil), 200, "me")
	if me.str("email") != "alice@example.com" || me.get("email_verified") != false || me.str("entitlements", "plan_id") != "free" {
		t.Fatalf("unexpected me: %s", me.raw)
	}
	e.verifyEmail(u)
	if me := e.do("GET", "/v1/me", u.access, nil); me.get("email_verified") != true {
		t.Fatal("email not verified")
	}
	e.expect(e.do("POST", "/v1/auth/verify-email", "", map[string]any{"token": e.tokenFromMail(u.email)}), 400, "token reuse")

	// Refresh rotation and reuse detection.
	r1 := e.expect(e.do("POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": u.refresh}), 200, "refresh")
	newRefresh := r1.str("refresh_token")
	if newRefresh == "" || newRefresh == u.refresh {
		t.Fatal("refresh token not rotated")
	}
	r2 := e.expect(e.do("POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": u.refresh}), 401, "reuse")
	if r2.errCode() != "refresh_token_reused" {
		t.Fatalf("expected reuse detection, got %s", r2.raw)
	}
	e.expect(e.do("POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": newRefresh}), 401, "family revoked")
	e.expect(e.do("GET", "/v1/me", r1.str("access_token"), nil), 401, "revoked session access token")

	// Login, logout.
	l := e.expect(e.login(u, "desktop", nil), 200, "login")
	e.expect(e.do("POST", "/v1/auth/logout", l.str("access_token"), nil), 204, "logout")
	e.expect(e.do("GET", "/v1/me", l.str("access_token"), nil), 401, "after logout")

	// Lockout after repeated failures.
	bad := u
	bad.password = "definitely the wrong password"
	for i := 0; i < 5; i++ {
		e.expect(e.login(bad, "web", nil), 401, "bad login")
	}
	lock := e.expect(e.login(u, "web", nil), 429, "locked")
	if lock.errCode() != "account_locked" || lock.header.Get("Retry-After") == "" {
		t.Fatalf("expected account_locked with Retry-After: %s", lock.raw)
	}
	// Unknown accounts produce the same error as wrong passwords.
	unk := e.expect(e.login(user{email: "nobody@example.com", password: "whatever password"}, "web", nil), 401, "unknown")
	if unk.errCode() != "invalid_credentials" {
		t.Fatalf("enumeration: %s", unk.raw)
	}
	var events int
	_ = e.app.Pool.QueryRow(context.Background(), `SELECT count(*) FROM security_events WHERE kind = 'login_locked'`).Scan(&events)
	if events == 0 {
		t.Fatal("lockout not recorded as security event")
	}
}

func TestWebCookieRefreshRequiresCSRFHeader(t *testing.T) {
	e := newEnv(t, nil)
	u := e.register("web@example.com", "web")
	if u.refresh != "" {
		t.Fatal("browser clients must not receive the refresh token in the body")
	}
	l := e.expect(e.login(u, "web", nil), 200, "login")
	var cookie string
	for _, c := range strings.Split(l.header.Get("Set-Cookie"), ";") {
		if strings.HasPrefix(strings.TrimSpace(c), auth.RefreshCookie+"=") {
			cookie = strings.TrimSpace(c)
		}
	}
	setCookie := l.header.Get("Set-Cookie")
	if cookie == "" || !strings.Contains(setCookie, "HttpOnly") || !strings.Contains(setCookie, "SameSite=Strict") || !strings.Contains(setCookie, "Path=/v1/auth/") {
		t.Fatalf("refresh cookie attributes: %q", setCookie)
	}
	e.expect(e.do("POST", "/v1/auth/refresh", "", nil, "Cookie", cookie), 403, "no csrf header")
	r := e.expect(e.do("POST", "/v1/auth/refresh", "", nil, "Cookie", cookie, auth.CSRFHeader, "1"), 200, "cookie refresh")
	if r.str("refresh_token") != "" || r.str("access_token") == "" {
		t.Fatalf("cookie refresh response: %s", r.raw)
	}
}

func TestMFAEnrollmentAndLogin(t *testing.T) {
	e := newEnv(t, nil)
	u := e.register("mfa@example.com", "web")
	setup := e.expect(e.do("POST", "/v1/auth/mfa/setup", u.access, nil), 200, "setup")
	secret, err := decodeB32(setup.str("secret"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	step := now.Unix() / 30
	e.expect(e.do("POST", "/v1/auth/mfa/enable", u.access, map[string]any{"code": "000000"}), 401, "wrong code")
	en := e.expect(e.do("POST", "/v1/auth/mfa/enable", u.access, map[string]any{"code": auth.TOTPCode(secret, step)}), 200, "enable")
	codes, _ := en.get("recovery_codes").([]any)
	if len(codes) != 10 {
		t.Fatalf("expected 10 recovery codes, got %v", en.raw)
	}
	r := e.expect(e.login(u, "web", nil), 401, "mfa required")
	if r.errCode() != "mfa_required" {
		t.Fatalf("got %s", r.raw)
	}
	// The enabling code cannot be replayed; the next step is accepted.
	e.expect(e.login(u, "web", map[string]any{"totp_code": auth.TOTPCode(secret, step)}), 401, "replay")
	ok := e.expect(e.login(u, "web", map[string]any{"totp_code": auth.TOTPCode(secret, step+1)}), 200, "totp login")
	if ok.str("access_token") == "" {
		t.Fatal("no token")
	}
	rc := codes[0].(string)
	e.expect(e.login(u, "web", map[string]any{"recovery_code": rc}), 200, "recovery login")
	e.expect(e.login(u, "web", map[string]any{"recovery_code": rc}), 401, "recovery reuse")
	e.expect(e.do("POST", "/v1/auth/mfa/disable", ok.str("access_token"), map[string]any{"password": u.password, "code": codes[1].(string)}), 204, "disable")
	e.expect(e.login(u, "web", nil), 200, "login without mfa")
}

func TestPasswordResetRevokesSessions(t *testing.T) {
	e := newEnv(t, nil)
	u := e.register("reset@example.com", "desktop")
	e.expect(e.do("POST", "/v1/auth/password/forgot", "", map[string]any{"email": "reset@example.com"}), 202, "forgot")
	e.expect(e.do("POST", "/v1/auth/password/forgot", "", map[string]any{"email": "unknown@example.com"}), 202, "forgot unknown (no enumeration)")
	tok := e.tokenFromMail(u.email)
	e.expect(e.do("POST", "/v1/auth/password/reset", "", map[string]any{"token": tok, "new_password": "short"}), 422, "weak")
	e.expect(e.do("POST", "/v1/auth/password/reset", "", map[string]any{"token": tok, "new_password": "brand new long passphrase 7"}), 204, "reset")
	e.expect(e.do("GET", "/v1/me", u.access, nil), 401, "old session revoked")
	e.expect(e.do("POST", "/v1/auth/refresh", "", map[string]any{"refresh_token": u.refresh}), 401, "old refresh revoked")
	u.password = "brand new long passphrase 7"
	e.expect(e.login(u, "web", nil), 200, "login with new password")
	e.expect(e.do("POST", "/v1/auth/password/reset", "", map[string]any{"token": tok, "new_password": "another new passphrase 8"}), 400, "token single use")
}

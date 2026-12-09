package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var fastParams = PasswordParams{Memory: 1024, Iterations: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32}

func TestPasswordHashRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse battery staple", fastParams)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=1024,t=1,p=1$") {
		t.Fatalf("unexpected encoding %q", h)
	}
	ok, rehash, err := VerifyPassword("correct horse battery staple", h, fastParams)
	if err != nil || !ok || rehash {
		t.Fatalf("verify: ok=%v rehash=%v err=%v", ok, rehash, err)
	}
	ok, _, _ = VerifyPassword("wrong password", h, fastParams)
	if ok {
		t.Fatal("wrong password accepted")
	}
	// Stored parameters weaker than the current policy must trigger a rehash.
	_, rehash, _ = VerifyPassword("correct horse battery staple", h, DefaultPasswordParams)
	if !rehash {
		t.Fatal("expected rehash for weaker parameters")
	}
}

func TestPasswordHashesAreSalted(t *testing.T) {
	a, _ := HashPassword("same password here", fastParams)
	b, _ := HashPassword("same password here", fastParams)
	if a == b {
		t.Fatal("identical hashes: salt missing")
	}
}

func TestVerifyRejectsMalformedAndAbusiveHashes(t *testing.T) {
	for _, h := range []string{"", "plain", "$argon2i$v=19$m=1024,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=999999999,t=1,p=1$c2FsdHNhbHQ$aGFzaA"} {
		if _, _, err := VerifyPassword("x", h, fastParams); err == nil {
			t.Errorf("expected error for %q", h)
		}
	}
}

func TestPasswordPolicy(t *testing.T) {
	cases := map[string]bool{
		"short":                  false,
		"1234567890":             false, // common
		"aaaaaaaaaaaa":           false, // repetitive
		"alice.smith-2025!":      false, // contains e-mail local part
		"Tr0ub4dor&3-extended":   true,
		"a long passphrase ok?":  true,
		strings.Repeat("x", 129): false,
	}
	for pw, want := range cases {
		err := ValidatePassword(pw, "alice.smith@example.com")
		if (err == nil) != want {
			t.Errorf("ValidatePassword(%q) = %v, want ok=%v", pw, err, want)
		}
	}
}

// RFC 6238 Appendix B test vectors (SHA-1, 8 digits); we use the low 6 digits.
func TestTOTPRFC6238Vectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	vectors := map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037"}
	for ts, want := range vectors {
		if got := TOTPCode(secret, ts/30); got != want {
			t.Errorf("t=%d: got %s want %s", ts, got, want)
		}
	}
}

func TestTOTPVerifyWindowAndReplay(t *testing.T) {
	secret := NewTOTPSecret()
	now := time.Unix(1_700_000_000, 0)
	step := now.Unix() / 30
	code := TOTPCode(secret, step)
	got, ok := VerifyTOTP(secret, code, now, 0)
	if !ok || got != step {
		t.Fatalf("current code rejected")
	}
	if _, ok := VerifyTOTP(secret, code, now, step); ok {
		t.Fatal("replayed code accepted")
	}
	if _, ok := VerifyTOTP(secret, TOTPCode(secret, step-1), now, 0); !ok {
		t.Fatal("previous step should be accepted (clock skew)")
	}
	if _, ok := VerifyTOTP(secret, TOTPCode(secret, step-3), now, 0); ok {
		t.Fatal("stale code accepted")
	}
	if _, ok := VerifyTOTP(secret, "12345", now, 0); ok {
		t.Fatal("short code accepted")
	}
	if url := OTPAuthURL("PATRIK VPN", "a@b.co", secret); !strings.HasPrefix(url, "otpauth://totp/PATRIK%20VPN:a@b.co?") {
		t.Fatalf("bad otpauth url %s", url)
	}
}

func TestAccessTokens(t *testing.T) {
	keys := map[string][]byte{"k1": []byte(strings.Repeat("a", 32)), "k2": []byte(strings.Repeat("b", 32))}
	iss, err := NewTokenIssuer(keys, "k1", "patrik-test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	uid, sid := uuid.New(), uuid.New()
	tok, _, err := iss.Issue(uid, sid, "desktop", true)
	if err != nil {
		t.Fatal(err)
	}
	c, err := iss.Verify(tok)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if c.Subject != uid.String() || c.SessionID != sid.String() || !c.MFA || c.ClientKind != "desktop" {
		t.Fatalf("claims mismatch: %+v", c)
	}
	// Key rotation: tokens signed with k1 stay valid after k2 becomes active.
	iss2, _ := NewTokenIssuer(keys, "k2", "patrik-test", time.Minute)
	if _, err := iss2.Verify(tok); err != nil {
		t.Fatalf("rotated issuer rejected old kid: %v", err)
	}
	// Removing the key invalidates its tokens.
	iss3, _ := NewTokenIssuer(map[string][]byte{"k2": keys["k2"]}, "k2", "patrik-test", time.Minute)
	if _, err := iss3.Verify(tok); err == nil {
		t.Fatal("token with removed kid accepted")
	}
	// Wrong issuer, tampering and expiry.
	other, _ := NewTokenIssuer(keys, "k1", "someone-else", time.Minute)
	if _, err := other.Verify(tok); err == nil {
		t.Fatal("wrong issuer accepted")
	}
	if _, err := iss.Verify(tok[:len(tok)-2] + "xx"); err == nil {
		t.Fatal("tampered token accepted")
	}
	iss.now = func() time.Time { return time.Now().Add(-10 * time.Minute) }
	old, _, _ := iss.Issue(uid, sid, "web", false)
	iss.now = time.Now
	if _, err := iss.Verify(old); err == nil {
		t.Fatal("expired token accepted")
	}
	if _, err := NewTokenIssuer(map[string][]byte{"k": []byte("short")}, "k", "x", time.Minute); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestRecoveryCodes(t *testing.T) {
	uid := uuid.New()
	code := newRecoveryCode()
	if len(code) != 11 || code[5] != '-' {
		t.Fatalf("unexpected format %q", code)
	}
	a := recoveryHash(uid, code)
	b := recoveryHash(uid, strings.ToLower(strings.ReplaceAll(code, "-", "")))
	if string(a) != string(b) {
		t.Fatal("normalization mismatch")
	}
	if string(recoveryHash(uuid.New(), code)) == string(a) {
		t.Fatal("recovery hash not bound to user")
	}
}

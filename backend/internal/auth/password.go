package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/httpx"
)

// PasswordParams are Argon2id cost parameters.
type PasswordParams struct {
	Memory      uint32 // KiB
	Iterations  uint32
	Parallelism uint8
	SaltLen     uint32
	KeyLen      uint32
}

// DefaultPasswordParams follow the OWASP Password Storage Cheat Sheet
// recommendation for Argon2id (m=19 MiB, t=2, p=1).
var DefaultPasswordParams = PasswordParams{Memory: 19 * 1024, Iterations: 2, Parallelism: 1, SaltLen: 16, KeyLen: 32}

var errBadHash = errors.New("auth: malformed password hash")

// HashPassword returns a PHC-formatted Argon2id hash.
func HashPassword(password string, p PasswordParams) (string, error) {
	salt := make([]byte, p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, p.Iterations, p.Memory, p.Parallelism, p.KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.Memory, p.Iterations, p.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword checks password against an encoded hash. needsRehash is true
// when the stored parameters are weaker than want.
func VerifyPassword(password, encoded string, want PasswordParams) (ok, needsRehash bool, err error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, false, errBadHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, false, errBadHash
	}
	var p PasswordParams
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Iterations, &p.Parallelism); err != nil {
		return false, false, errBadHash
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, false, errBadHash
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) == 0 {
		return false, false, errBadHash
	}
	if p.Memory > 1<<21 || p.Iterations > 20 || p.Parallelism == 0 {
		return false, false, errBadHash // refuse absurd parameters (DoS)
	}
	got := argon2.IDKey([]byte(password), salt, p.Iterations, p.Memory, p.Parallelism, uint32(len(key)))
	ok = subtle.ConstantTimeCompare(got, key) == 1
	needsRehash = p.Memory < want.Memory || p.Iterations < want.Iterations || uint32(len(key)) < want.KeyLen
	return ok, needsRehash, nil
}

// commonPasswords is a short deny-list of the most frequently breached passwords
// that also satisfy the length rule.
var commonPasswords = map[string]struct{}{
	"1234567890": {}, "12345678910": {}, "123456789a": {}, "1q2w3e4r5t": {}, "qwertyuiop": {},
	"password12": {}, "password123": {}, "password1234": {}, "passw0rd123": {}, "iloveyou12": {},
	"0987654321": {}, "1111111111": {}, "abcdefghij": {}, "qwerty1234": {}, "qwerty12345": {},
	"letmein123": {}, "welcome123": {}, "administrator": {}, "princess123": {}, "football123": {},
	"monkey1234": {}, "sunshine123": {}, "baseball123": {}, "superman123": {}, "trustno1234": {},
	"zxcvbnm123": {}, "asdfghjkl1": {}, "1qaz2wsx3edc": {}, "changeme123": {}, "patrikvpn123": {},
}

// ValidatePassword enforces the password policy (length 10–128, not common,
// not derived from the e-mail address).
func ValidatePassword(password, email string) error {
	n := utf8.RuneCountInString(password)
	switch {
	case n < 10:
		return weak("password must be at least 10 characters")
	case n > 128:
		return weak("password must be at most 128 characters")
	}
	lower := strings.ToLower(password)
	if _, bad := commonPasswords[lower]; bad {
		return weak("this password is too common")
	}
	if local, _, ok := strings.Cut(strings.ToLower(email), "@"); ok && len(local) >= 4 && strings.Contains(lower, local) {
		return weak("password must not contain your e-mail address")
	}
	distinct := map[rune]struct{}{}
	for _, r := range password {
		distinct[r] = struct{}{}
	}
	if len(distinct) < 5 {
		return weak("password is too repetitive")
	}
	return nil
}

func weak(msg string) error {
	return &httpx.Error{Status: 422, Code: "weak_password", Message: msg, Fields: map[string]string{"password": msg}}
}

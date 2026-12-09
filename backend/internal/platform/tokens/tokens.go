// Package tokens generates high-entropy opaque tokens and their storage hashes.
// Only hashes are persisted; the plaintext token is shown to its owner once.
package tokens

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strings"
)

// Token prefixes make leaked credentials easy to identify in secret scanners.
const (
	PrefixRefresh    = "pvr_"
	PrefixEmail      = "pve_"
	PrefixNode       = "pvn_"
	PrefixEnrollment = "pvx_"
)

// New returns prefix + 32 random bytes (base64url, no padding).
func New(prefix string) string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("tokens: crypto/rand failed: " + err.Error())
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// Hash returns the SHA-256 digest used to look tokens up. A fast hash is
// appropriate because tokens carry 256 bits of entropy.
func Hash(token string) []byte {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return sum[:]
}

// Equal compares two hashes in constant time.
func Equal(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }

// HasPrefix validates the expected token prefix and plausible length.
func HasPrefix(token, prefix string) bool {
	return strings.HasPrefix(token, prefix) && len(token) == len(prefix)+43
}

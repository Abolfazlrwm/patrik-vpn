// Package secretbox encrypts small secrets at rest (e.g. TOTP seeds) with
// AES-256-GCM using a versioned key ring so keys can be rotated without
// re-encrypting everything at once.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// ErrDecrypt is returned for any authentication/decoding failure.
var ErrDecrypt = errors.New("secretbox: unable to decrypt value")

// Box seals and opens values. Sealed format: "<kid>:<base64url(nonce|ciphertext)>".
type Box struct {
	active string
	aeads  map[string]cipher.AEAD
}

// New creates a Box from kid -> 32-byte keys.
func New(keys map[string][]byte, active string) (*Box, error) {
	if _, ok := keys[active]; !ok {
		return nil, fmt.Errorf("secretbox: active key %q missing", active)
	}
	b := &Box{active: active, aeads: map[string]cipher.AEAD{}}
	for kid, key := range keys {
		if strings.Contains(kid, ":") {
			return nil, fmt.Errorf("secretbox: key id %q must not contain ':'", kid)
		}
		if len(key) != 32 {
			return nil, fmt.Errorf("secretbox: key %q must be 32 bytes", kid)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		b.aeads[kid] = aead
	}
	return b, nil
}

// Seal encrypts plaintext. aad binds the ciphertext to its context (e.g. the
// owning user id) so values cannot be swapped between rows.
func (b *Box) Seal(plaintext, aad []byte) (string, error) {
	aead := b.aeads[b.active]
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := aead.Seal(nonce, nonce, plaintext, aad)
	return b.active + ":" + base64.RawURLEncoding.EncodeToString(out), nil
}

// Open decrypts a value produced by Seal.
func (b *Box) Open(sealed string, aad []byte) ([]byte, error) {
	kid, payload, ok := strings.Cut(sealed, ":")
	if !ok {
		return nil, ErrDecrypt
	}
	aead, ok := b.aeads[kid]
	if !ok {
		return nil, ErrDecrypt
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || len(raw) < aead.NonceSize()+aead.Overhead() {
		return nil, ErrDecrypt
	}
	pt, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

// NeedsRotation reports whether sealed was produced with a non-active key.
func (b *Box) NeedsRotation(sealed string) bool {
	kid, _, _ := strings.Cut(sealed, ":")
	return kid != b.active
}

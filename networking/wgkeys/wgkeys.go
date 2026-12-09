// Package wgkeys handles WireGuard Curve25519 keys.
package wgkeys

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"

	"golang.org/x/crypto/curve25519"
)

// Key is a 32-byte WireGuard key.
type Key [32]byte

// GeneratePrivate returns a new clamped private key.
func GeneratePrivate() (Key, error) {
	var k Key
	if _, err := rand.Read(k[:]); err != nil {
		return Key{}, err
	}
	k[0] &= 248
	k[31] = (k[31] & 127) | 64
	return k, nil
}

// Public derives the public key from a private key.
func (k Key) Public() Key {
	var pub Key
	out, err := curve25519.X25519(k[:], curve25519.Basepoint)
	if err != nil {
		panic("wgkeys: invalid private key: " + err.Error())
	}
	copy(pub[:], out)
	return pub
}

// String returns the standard base64 encoding.
func (k Key) String() string { return base64.StdEncoding.EncodeToString(k[:]) }

// Hex returns the hex encoding used by the WireGuard UAPI.
func (k Key) Hex() string { return hex.EncodeToString(k[:]) }

// IsZero reports whether the key is unset.
func (k Key) IsZero() bool { return k == Key{} }

// Parse decodes a base64 key.
func Parse(s string) (Key, error) {
	var k Key
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return k, errors.New("wgkeys: key must be 32 bytes of base64")
	}
	copy(k[:], b)
	return k, nil
}

// ParseHex decodes a hex key (UAPI output).
func ParseHex(s string) (Key, error) {
	var k Key
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		return k, errors.New("wgkeys: key must be 32 bytes of hex")
	}
	copy(k[:], b)
	return k, nil
}

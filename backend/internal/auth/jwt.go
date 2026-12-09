package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const accessAudience = "patrik-api"

// AccessClaims are carried in short-lived access tokens.
type AccessClaims struct {
	jwt.RegisteredClaims
	SessionID  string `json:"sid"`
	ClientKind string `json:"knd"`
	MFA        bool   `json:"mfa"`
}

// TokenIssuer signs and verifies access tokens (HS256) with key rotation by kid.
type TokenIssuer struct {
	keys   map[string][]byte
	active string
	issuer string
	ttl    time.Duration
	now    func() time.Time
}

// NewTokenIssuer creates an issuer. keys maps kid -> secret (>= 32 bytes).
func NewTokenIssuer(keys map[string][]byte, active, issuer string, ttl time.Duration) (*TokenIssuer, error) {
	if len(keys[active]) < 32 {
		return nil, errors.New("auth: active JWT key missing or shorter than 32 bytes")
	}
	return &TokenIssuer{keys: keys, active: active, issuer: issuer, ttl: ttl, now: time.Now}, nil
}

// TTL returns the access token lifetime.
func (t *TokenIssuer) TTL() time.Duration { return t.ttl }

// Issue creates a signed access token.
func (t *TokenIssuer) Issue(userID, sessionID uuid.UUID, clientKind string, mfa bool) (string, time.Time, error) {
	now := t.now()
	exp := now.Add(t.ttl)
	claims := AccessClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    t.issuer,
			Subject:   userID.String(),
			Audience:  jwt.ClaimStrings{accessAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now.Add(-5 * time.Second)),
			ExpiresAt: jwt.NewNumericDate(exp),
			ID:        uuid.NewString(),
		},
		SessionID:  sessionID.String(),
		ClientKind: clientKind,
		MFA:        mfa,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tok.Header["kid"] = t.active
	s, err := tok.SignedString(t.keys[t.active])
	return s, exp, err
}

// Verify validates signature, issuer, audience and expiry.
func (t *TokenIssuer) Verify(raw string) (*AccessClaims, error) {
	claims := &AccessClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(tok *jwt.Token) (any, error) {
		kid, _ := tok.Header["kid"].(string)
		key, ok := t.keys[kid]
		if !ok {
			return nil, fmt.Errorf("unknown key id %q", kid)
		}
		return key, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(t.issuer),
		jwt.WithAudience(accessAudience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(30*time.Second),
		jwt.WithTimeFunc(t.now),
	)
	if err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(claims.Subject); err != nil {
		return nil, errors.New("invalid subject")
	}
	if _, err := uuid.Parse(claims.SessionID); err != nil {
		return nil, errors.New("invalid session id")
	}
	return claims, nil
}

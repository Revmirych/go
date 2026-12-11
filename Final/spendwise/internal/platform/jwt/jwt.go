// Package jwt issues and verifies the HS256 access tokens.
//
// The auth service signs tokens, while the gateway (HTTP middleware) and the
// ledger (gRPC interceptor) verify them, so the secret, issuer and TTL are read
// from one configuration and handled by this package in all three binaries.
package jwt

import (
	"errors"
	"fmt"
	"strings"
	"time"

	jwtlib "github.com/golang-jwt/jwt/v5"
)

// ErrInvalidToken is returned for any token that cannot be trusted.
var ErrInvalidToken = errors.New("invalid token")

// Identity is the authenticated principal carried by a token.
type Identity struct {
	UserID    string
	Email     string
	ExpiresAt time.Time
}

type claims struct {
	Email string `json:"email"`
	jwtlib.RegisteredClaims
}

// Manager creates and parses tokens.
type Manager struct {
	secret []byte
	issuer string
	ttl    time.Duration
	now    func() time.Time
}

// NewManager validates the settings and returns a token manager.
func NewManager(secret, issuer string, ttl time.Duration) (*Manager, error) {
	if len(strings.TrimSpace(secret)) < 16 {
		return nil, errors.New("jwt: secret must be at least 16 characters long")
	}
	if strings.TrimSpace(issuer) == "" {
		return nil, errors.New("jwt: issuer must not be empty")
	}
	if ttl <= 0 {
		return nil, errors.New("jwt: ttl must be positive")
	}
	return &Manager{
		secret: []byte(secret),
		issuer: issuer,
		ttl:    ttl,
		now:    func() time.Time { return time.Now().UTC() },
	}, nil
}

// TTL reports the configured token lifetime.
func (m *Manager) TTL() time.Duration { return m.ttl }

// Issuer reports the configured issuer.
func (m *Manager) Issuer() string { return m.issuer }

// Issue signs a token for the given user.
func (m *Manager) Issue(userID, email string) (string, time.Time, error) {
	if strings.TrimSpace(userID) == "" {
		return "", time.Time{}, errors.New("jwt: user id is required")
	}
	now := m.now()
	expires := now.Add(m.ttl)

	cl := claims{
		Email: email,
		RegisteredClaims: jwtlib.RegisteredClaims{
			Subject:   userID,
			Issuer:    m.issuer,
			IssuedAt:  jwtlib.NewNumericDate(now),
			NotBefore: jwtlib.NewNumericDate(now.Add(-time.Minute)),
			ExpiresAt: jwtlib.NewNumericDate(expires),
		},
	}

	signed, err := jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, cl).SignedString(m.secret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("jwt: sign token: %w", err)
	}
	return signed, expires, nil
}

// Verify parses and validates a token, returning the identity it carries.
func (m *Manager) Verify(raw string) (Identity, error) {
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "Bearer "))
	if raw == "" {
		return Identity{}, fmt.Errorf("%w: empty token", ErrInvalidToken)
	}

	parsed := &claims{}
	token, err := jwtlib.ParseWithClaims(raw, parsed, func(t *jwtlib.Token) (any, error) {
		if _, ok := t.Method.(*jwtlib.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("%w: unexpected signing method %q", ErrInvalidToken, t.Header["alg"])
		}
		return m.secret, nil
	},
		jwtlib.WithValidMethods([]string{jwtlib.SigningMethodHS256.Alg()}),
		jwtlib.WithIssuer(m.issuer),
		jwtlib.WithExpirationRequired(),
		jwtlib.WithTimeFunc(m.now),
	)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %s", ErrInvalidToken, err.Error())
	}
	if !token.Valid {
		return Identity{}, fmt.Errorf("%w: token is not valid", ErrInvalidToken)
	}
	if strings.TrimSpace(parsed.Subject) == "" {
		return Identity{}, fmt.Errorf("%w: subject is empty", ErrInvalidToken)
	}

	var expires time.Time
	if parsed.ExpiresAt != nil {
		expires = parsed.ExpiresAt.Time
	}
	return Identity{UserID: parsed.Subject, Email: parsed.Email, ExpiresAt: expires}, nil
}

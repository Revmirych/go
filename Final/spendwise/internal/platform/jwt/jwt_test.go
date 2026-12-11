package jwt

import (
	"errors"
	"strings"
	"testing"
	"time"

	jwtlib "github.com/golang-jwt/jwt/v5"
)

func newManager(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager("unit-test-secret-0123456789", "spendwise-test", time.Hour)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	fixed := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return fixed }
	return m
}

func TestManagerValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		secret  string
		issuer  string
		ttl     time.Duration
		wantErr bool
	}{
		{name: "valid", secret: "0123456789abcdef", issuer: "spendwise", ttl: time.Hour},
		{name: "short secret", secret: "short", issuer: "spendwise", ttl: time.Hour, wantErr: true},
		{name: "empty issuer", secret: "0123456789abcdef", issuer: "", ttl: time.Hour, wantErr: true},
		{name: "zero ttl", secret: "0123456789abcdef", issuer: "spendwise", ttl: 0, wantErr: true},
	}
	for _, tc := range cases {
		_, err := NewManager(tc.secret, tc.issuer, tc.ttl)
		if tc.wantErr && err == nil {
			t.Fatalf("%s: expected an error", tc.name)
		}
		if !tc.wantErr && err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
	}
}

func TestIssueAndVerify(t *testing.T) {
	t.Parallel()

	m := newManager(t)
	token, expires, err := m.Issue("user-1", "user@example.com")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if token == "" || expires.IsZero() {
		t.Fatal("token and expiry must be returned")
	}
	if m.TTL() != time.Hour || m.Issuer() != "spendwise-test" {
		t.Fatalf("accessors: ttl=%v issuer=%q", m.TTL(), m.Issuer())
	}

	identity, err := m.Verify(token)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if identity.UserID != "user-1" || identity.Email != "user@example.com" {
		t.Fatalf("identity = %+v", identity)
	}
	if !identity.ExpiresAt.Equal(expires) {
		t.Fatalf("expiry = %s, want %s", identity.ExpiresAt, expires)
	}

	// A bearer prefix is accepted as well.
	identity, err = m.Verify("Bearer " + token)
	if err != nil || identity.UserID != "user-1" {
		t.Fatalf("Verify(Bearer ...) = %+v, %v", identity, err)
	}
}

func TestVerifyRejectsBadTokens(t *testing.T) {
	t.Parallel()

	m := newManager(t)

	tests := []struct {
		name  string
		token string
	}{
		{name: "empty", token: ""},
		{name: "garbage", token: "not.a.token"},
		{name: "only two parts", token: "header.payload"},
	}
	for _, tc := range tests {
		if _, err := m.Verify(tc.token); err == nil {
			t.Fatalf("%s: expected an error", tc.name)
		}
	}
}

func TestVerifyRejectsForeignSecret(t *testing.T) {
	t.Parallel()

	issuer := newManager(t)
	token, _, err := issuer.Issue("user-1", "user@example.com")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	other, err := NewManager("another-secret-0123456789", "spendwise-test", time.Hour)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	other.now = issuer.now
	if _, err := other.Verify(token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("error = %v, want ErrInvalidToken", err)
	}
}

func TestVerifyRejectsWrongIssuer(t *testing.T) {
	t.Parallel()

	issuer := newManager(t)
	token, _, err := issuer.Issue("user-1", "user@example.com")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	other, err := NewManager("unit-test-secret-0123456789", "another-issuer", time.Hour)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	other.now = issuer.now
	if _, err := other.Verify(token); err == nil {
		t.Fatal("a token of another issuer must be rejected")
	}
}

func TestVerifyRejectsExpiredToken(t *testing.T) {
	t.Parallel()

	m := newManager(t)
	token, _, err := m.Issue("user-1", "user@example.com")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	m.now = func() time.Time { return time.Date(2026, 3, 15, 14, 0, 0, 0, time.UTC) }
	if _, err := m.Verify(token); err == nil {
		t.Fatal("an expired token must be rejected")
	}
}

func TestVerifyRejectsAlgNone(t *testing.T) {
	t.Parallel()

	m := newManager(t)
	unsigned := jwtlib.NewWithClaims(jwtlib.SigningMethodNone, jwtlib.RegisteredClaims{
		Subject:   "attacker",
		Issuer:    "spendwise-test",
		ExpiresAt: jwtlib.NewNumericDate(time.Now().Add(time.Hour)),
	})
	raw, err := unsigned.SignedString(jwtlib.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("sign none: %v", err)
	}
	if _, err := m.Verify(raw); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("error = %v, want ErrInvalidToken", err)
	}
}

func TestVerifyRejectsEmptySubject(t *testing.T) {
	t.Parallel()

	m := newManager(t)
	cl := claims{Email: "user@example.com"}
	cl.RegisteredClaims = jwtlib.RegisteredClaims{
		Issuer:    "spendwise-test",
		ExpiresAt: jwtlib.NewNumericDate(m.now().Add(time.Hour)),
	}
	raw, err := jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, cl).SignedString([]byte("unit-test-secret-0123456789"))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if _, err := m.Verify(raw); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("error = %v, want ErrInvalidToken", err)
	}
	if !strings.Contains(ErrInvalidToken.Error(), "invalid token") {
		t.Fatal("unexpected sentinel message")
	}
}

package service_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/spendwise/spendwise/internal/auth/domain"
	"github.com/spendwise/spendwise/internal/auth/password"
	authservice "github.com/spendwise/spendwise/internal/auth/service"
	"github.com/spendwise/spendwise/internal/platform/jwt"
)

// fakeUsers is an in-memory domain.Repository.
type fakeUsers struct {
	mu    sync.Mutex
	items map[string]domain.User
	seq   int
}

func newFakeUsers() *fakeUsers { return &fakeUsers{items: make(map[string]domain.User)} }

func (r *fakeUsers) CreateUser(_ context.Context, u domain.User) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.items[u.Email]; exists {
		return domain.User{}, fmt.Errorf("%w: %s", domain.ErrUserExists, u.Email)
	}
	r.seq++
	u.ID = fmt.Sprintf("user-%d", r.seq)
	u.CreatedAt = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	r.items[u.Email] = u
	return u, nil
}

func (r *fakeUsers) UserByEmail(_ context.Context, email string) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	u, ok := r.items[email]
	if !ok {
		return domain.User{}, fmt.Errorf("%w: %s", domain.ErrNotFound, email)
	}
	return u, nil
}

func (r *fakeUsers) UserByID(_ context.Context, id string) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, u := range r.items {
		if u.ID == id {
			return u, nil
		}
	}
	return domain.User{}, fmt.Errorf("%w: %s", domain.ErrNotFound, id)
}

func newAuthService(t *testing.T) (*authservice.Service, *fakeUsers) {
	t.Helper()

	tokens, err := jwt.NewManager("unit-test-secret-0123456789", "spendwise-test", time.Hour)
	if err != nil {
		t.Fatalf("jwt: %v", err)
	}
	users := newFakeUsers()
	svc, err := authservice.New(authservice.Options{
		Users:  users,
		Hasher: password.NewBcrypt(4), // fast cost for tests
		Tokens: tokens,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}
	return svc, users
}

func TestRegisterAndLogin(t *testing.T) {
	t.Parallel()

	svc, users := newAuthService(t)
	ctx := context.Background()

	user, err := svc.Register(ctx, "User@Example.com", "secret123", "Иван")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if user.Email != "user@example.com" {
		t.Fatalf("email = %q, must be normalised", user.Email)
	}
	if user.PasswordHash != "" {
		t.Fatal("the password hash must never leave the service")
	}
	if user.ID == "" {
		t.Fatal("the user id must be assigned")
	}
	if users.items["user@example.com"].PasswordHash == "" {
		t.Fatal("the hash must be stored")
	}
	if users.items["user@example.com"].PasswordHash == "secret123" {
		t.Fatal("the password must not be stored in clear text")
	}

	session, err := svc.Login(ctx, "user@example.com", "secret123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if session.Token == "" || session.ExpiresAt.IsZero() {
		t.Fatalf("session = %+v", session)
	}
	if session.User.PasswordHash != "" {
		t.Fatal("the session must not carry the hash")
	}

	identity, err := svc.ValidateToken(ctx, session.Token)
	if err != nil {
		t.Fatalf("ValidateToken: %v", err)
	}
	if identity.UserID != user.ID {
		t.Fatalf("identity = %+v", identity)
	}
}

func TestRegisterValidation(t *testing.T) {
	t.Parallel()

	svc, _ := newAuthService(t)
	ctx := context.Background()

	cases := []struct {
		name     string
		email    string
		password string
		want     error
	}{
		{name: "bad email", email: "not-an-email", password: "secret123", want: domain.ErrValidation},
		{name: "empty email", email: "", password: "secret123", want: domain.ErrValidation},
		{name: "short password", email: "a@example.com", password: "short", want: domain.ErrValidation},
		{name: "blank password", email: "a@example.com", password: "        ", want: domain.ErrValidation},
	}
	for _, tc := range cases {
		_, err := svc.Register(ctx, tc.email, tc.password, "")
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s: error = %v, want %v", tc.name, err, tc.want)
		}
	}

	if _, err := svc.Register(ctx, "a@example.com", "secret123", string(make([]rune, 200))); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("long name: error = %v", err)
	}
}

func TestRegisterDuplicate(t *testing.T) {
	t.Parallel()

	svc, _ := newAuthService(t)
	ctx := context.Background()

	if _, err := svc.Register(ctx, "dup@example.com", "secret123", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, err := svc.Register(ctx, "dup@example.com", "secret123", ""); !errors.Is(err, domain.ErrUserExists) {
		t.Fatalf("error = %v, want ErrUserExists", err)
	}
}

func TestLoginRejectsBadCredentials(t *testing.T) {
	t.Parallel()

	svc, _ := newAuthService(t)
	ctx := context.Background()

	if _, err := svc.Register(ctx, "user@example.com", "secret123", ""); err != nil {
		t.Fatalf("Register: %v", err)
	}

	if _, err := svc.Login(ctx, "user@example.com", "wrong-password"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("wrong password: error = %v", err)
	}
	if _, err := svc.Login(ctx, "unknown@example.com", "secret123"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("unknown user: error = %v, must not leak the account state", err)
	}
	if _, err := svc.Login(ctx, "", ""); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("empty credentials: error = %v", err)
	}
}

func TestGetUser(t *testing.T) {
	t.Parallel()

	svc, _ := newAuthService(t)
	ctx := context.Background()

	user, err := svc.Register(ctx, "user@example.com", "secret123", "Иван")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	found, err := svc.GetUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetUser: %v", err)
	}
	if found.Email != "user@example.com" || found.PasswordHash != "" {
		t.Fatalf("user = %+v", found)
	}

	if _, err := svc.GetUser(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
	if _, err := svc.GetUser(ctx, " "); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("error = %v, want ErrValidation", err)
	}
}

func TestValidateTokenRejectsBadToken(t *testing.T) {
	t.Parallel()

	svc, _ := newAuthService(t)
	if _, err := svc.ValidateToken(context.Background(), "garbage"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("error = %v, want ErrUnauthorized", err)
	}
}

func TestServiceOptionsValidation(t *testing.T) {
	t.Parallel()

	if _, err := authservice.New(authservice.Options{}); err == nil {
		t.Fatal("empty options must be rejected")
	}
}

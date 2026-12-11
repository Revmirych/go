// Package service contains the registration/login use cases of the auth
// service.
package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/spendwise/spendwise/internal/auth/domain"
	"github.com/spendwise/spendwise/internal/auth/password"
	"github.com/spendwise/spendwise/internal/platform/jwt"
)

// Options are the dependencies of the auth service.
type Options struct {
	Users  domain.Repository
	Hasher domain.PasswordHasher
	Tokens *jwt.Manager
	Logger *slog.Logger
}

// Service implements registration, login and token validation.
type Service struct {
	users  domain.Repository
	hasher domain.PasswordHasher
	tokens *jwt.Manager
	log    *slog.Logger
}

// New validates the options and builds the service.
func New(o Options) (*Service, error) {
	switch {
	case o.Users == nil:
		return nil, errors.New("auth service: user repository is required")
	case o.Hasher == nil:
		return nil, errors.New("auth service: password hasher is required")
	case o.Tokens == nil:
		return nil, errors.New("auth service: token manager is required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Service{users: o.Users, hasher: o.Hasher, tokens: o.Tokens, log: o.Logger}, nil
}

// Session is the result of a successful login.
type Session struct {
	User      domain.User
	Token     string
	ExpiresAt time.Time
}

// Register creates an account.
func (s *Service) Register(ctx context.Context, email, plainPassword, name string) (domain.User, error) {
	user, err := domain.NewUser(email, name)
	if err != nil {
		return domain.User{}, err
	}
	if err := domain.ValidatePassword(plainPassword); err != nil {
		return domain.User{}, err
	}

	hash, err := s.hasher.Hash(plainPassword)
	if err != nil {
		return domain.User{}, fmtInternal(err)
	}
	user.PasswordHash = hash

	stored, err := s.users.CreateUser(ctx, user)
	if err != nil {
		if errors.Is(err, domain.ErrUserExists) {
			return domain.User{}, err
		}
		return domain.User{}, err
	}

	s.log.Info("user registered", slog.String("user_id", stored.ID))
	stored.PasswordHash = ""
	return stored, nil
}

// Login verifies the credentials and issues a JWT.
func (s *Service) Login(ctx context.Context, email, plainPassword string) (Session, error) {
	normalized := domain.NormalizeEmail(email)
	if normalized == "" || plainPassword == "" {
		return Session{}, domain.ErrInvalidCredentials
	}

	user, err := s.users.UserByEmail(ctx, normalized)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			// Do not leak whether the account exists.
			return Session{}, domain.ErrInvalidCredentials
		}
		return Session{}, err
	}

	if err := s.hasher.Compare(user.PasswordHash, plainPassword); err != nil {
		if errors.Is(err, password.ErrMismatch) {
			s.log.Warn("login rejected", slog.String("email", normalized))
			return Session{}, domain.ErrInvalidCredentials
		}
		return Session{}, fmtInternal(err)
	}

	token, expiresAt, err := s.tokens.Issue(user.ID, user.Email)
	if err != nil {
		return Session{}, fmtInternal(err)
	}

	s.log.Info("user logged in", slog.String("user_id", user.ID))
	user.PasswordHash = ""
	return Session{User: user, Token: token, ExpiresAt: expiresAt}, nil
}

// GetUser returns a profile by id.
func (s *Service) GetUser(ctx context.Context, id string) (domain.User, error) {
	if strings.TrimSpace(id) == "" {
		return domain.User{}, domain.Validationf("user_id", "is required")
	}
	user, err := s.users.UserByID(ctx, id)
	if err != nil {
		return domain.User{}, err
	}
	user.PasswordHash = ""
	return user, nil
}

// ValidateToken verifies a JWT and returns its identity.
func (s *Service) ValidateToken(ctx context.Context, raw string) (jwt.Identity, error) {
	identity, err := s.tokens.Verify(raw)
	if err != nil {
		return jwt.Identity{}, domain.ErrUnauthorized
	}
	return identity, nil
}

// TokenTTL reports the configured access token lifetime.
func (s *Service) TokenTTL() time.Duration { return s.tokens.TTL() }

func fmtInternal(err error) error {
	return errors.Join(domain.ErrInternal, err)
}

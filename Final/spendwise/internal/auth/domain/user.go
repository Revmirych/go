// Package domain contains the user entity and the rules of the auth service.
package domain

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

// Sentinel errors of the auth domain.
var (
	ErrValidation         = errors.New("validation failed")
	ErrNotFound           = errors.New("user not found")
	ErrUserExists         = errors.New("user already exists")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrUnauthorized       = errors.New("unauthorized")
	ErrInternal           = errors.New("internal error")
)

// Machine readable error codes shared with the HTTP API.
const (
	CodeValidation         = "validation_error"
	CodeNotFound           = "not_found"
	CodeUserExists         = "already_exists"
	CodeInvalidCredentials = "invalid_credentials"
	CodeUnauthorized       = "unauthorized"
	CodeInternal           = "internal_error"
)

// ValidationError describes a single invalid field.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("%s: %s", ErrValidation.Error(), e.Message)
	}
	return fmt.Sprintf("%s: %s: %s", ErrValidation.Error(), e.Field, e.Message)
}

// Unwrap allows errors.Is(err, ErrValidation).
func (e *ValidationError) Unwrap() error { return ErrValidation }

// Validationf builds a ValidationError.
func Validationf(field, format string, args ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// User is an account of the Spendwise system.
type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	Name         string    `json:"name"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
}

// PasswordHasher hashes and verifies passwords.
type PasswordHasher interface {
	Hash(plain string) (string, error)
	Compare(hash, plain string) error
}

// Repository persists users.
type Repository interface {
	CreateUser(ctx context.Context, user User) (User, error)
	UserByEmail(ctx context.Context, email string) (User, error)
	UserByID(ctx context.Context, id string) (User, error)
}

// NormalizeEmail lower-cases and trims an e-mail address.
func NormalizeEmail(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// NormalizeName trims a display name.
func NormalizeName(raw string) string { return strings.TrimSpace(raw) }

// NewUser validates the profile fields and builds a user entity.
// The password itself is hashed by the service, never stored in clear text.
func NewUser(email, name string) (User, error) {
	normalized := NormalizeEmail(email)
	if err := ValidateEmail(normalized); err != nil {
		return User{}, err
	}

	normalizedName := NormalizeName(name)
	if utf8.RuneCountInString(normalizedName) > 100 {
		return User{}, Validationf("name", "must be at most 100 characters")
	}

	return User{Email: normalized, Name: normalizedName}, nil
}

// ValidateEmail checks that the value is a plain e-mail address.
func ValidateEmail(email string) error {
	if email == "" {
		return Validationf("email", "is required")
	}
	if len(email) > 254 {
		return Validationf("email", "must be at most 254 characters")
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || addr.Name != "" {
		return Validationf("email", "must be a valid e-mail address")
	}
	return nil
}

// MinPasswordLength is the smallest accepted password.
const MinPasswordLength = 8

// MaxPasswordLength is the bcrypt input limit.
const MaxPasswordLength = 72

// ValidatePassword enforces the password policy.
func ValidatePassword(p string) error {
	if len(p) < MinPasswordLength {
		return Validationf("password", "must be at least %d characters long", MinPasswordLength)
	}
	if len(p) > MaxPasswordLength {
		return Validationf("password", "must be at most %d bytes long", MaxPasswordLength)
	}
	if strings.TrimSpace(p) == "" {
		return Validationf("password", "must not be blank")
	}
	return nil
}

// ErrorCode maps an auth error to the machine readable API code.
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrValidation):
		return CodeValidation
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrUserExists):
		return CodeUserExists
	case errors.Is(err, ErrInvalidCredentials):
		return CodeInvalidCredentials
	case errors.Is(err, ErrUnauthorized):
		return CodeUnauthorized
	default:
		return CodeInternal
	}
}

// PublicMessage renders the error for an API response.
func PublicMessage(err error) string {
	if err == nil {
		return ""
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		if ve.Field == "" {
			return ve.Message
		}
		return fmt.Sprintf("%s: %s", ve.Field, ve.Message)
	}
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		return "invalid email or password"
	case errors.Is(err, ErrUserExists):
		return "a user with this e-mail already exists"
	case errors.Is(err, ErrNotFound):
		return "user does not exist"
	case errors.Is(err, ErrUnauthorized):
		return "authentication required"
	case errors.Is(err, ErrInternal):
		return "internal error"
	default:
		return err.Error()
	}
}

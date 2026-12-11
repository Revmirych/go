package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/spendwise/spendwise/internal/auth/domain"
)

func TestNewUser(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		email     string
		userName  string
		wantErr   bool
		wantEmail string
		wantField string
	}{
		{name: "normalises", email: "  User@Example.COM ", userName: "  Иван ", wantEmail: "user@example.com"},
		{name: "empty email", email: "", wantErr: true, wantField: "email"},
		{name: "no at sign", email: "user.example.com", wantErr: true, wantField: "email"},
		{name: "display name", email: "Иван <user@example.com>", wantErr: true, wantField: "email"},
		{name: "too long email", email: strings.Repeat("a", 250) + "@example.com", wantErr: true, wantField: "email"},
		{name: "long name", email: "user@example.com", userName: strings.Repeat("ж", 101), wantErr: true, wantField: "name"},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := domain.NewUser(tt.email, tt.userName)
			if tt.wantErr {
				if !errors.Is(err, domain.ErrValidation) {
					t.Fatalf("error = %v, want ErrValidation", err)
				}
				var ve *domain.ValidationError
				if errors.As(err, &ve) && ve.Field != tt.wantField {
					t.Fatalf("field = %q, want %q", ve.Field, tt.wantField)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Email != tt.wantEmail {
				t.Fatalf("email = %q, want %q", got.Email, tt.wantEmail)
			}
			if strings.TrimSpace(got.Name) != got.Name {
				t.Fatalf("name = %q must be trimmed", got.Name)
			}
		})
	}
}

func TestValidatePassword(t *testing.T) {
	t.Parallel()

	if err := domain.ValidatePassword("secret123"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := domain.ValidatePassword("short"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("short password: error = %v", err)
	}
	if err := domain.ValidatePassword(strings.Repeat("a", 73)); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("long password: error = %v", err)
	}
	if err := domain.ValidatePassword("        "); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("blank password: error = %v", err)
	}
}

func TestErrorCodes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		err  error
		code string
	}{
		{err: nil, code: ""},
		{err: domain.Validationf("email", "bad"), code: domain.CodeValidation},
		{err: domain.ErrNotFound, code: domain.CodeNotFound},
		{err: domain.ErrUserExists, code: domain.CodeUserExists},
		{err: domain.ErrInvalidCredentials, code: domain.CodeInvalidCredentials},
		{err: domain.ErrUnauthorized, code: domain.CodeUnauthorized},
		{err: errors.New("boom"), code: domain.CodeInternal},
	}
	for _, tc := range cases {
		if got := domain.ErrorCode(tc.err); got != tc.code {
			t.Fatalf("ErrorCode(%v) = %q, want %q", tc.err, got, tc.code)
		}
	}

	if msg := domain.PublicMessage(domain.ErrInvalidCredentials); msg != "invalid email or password" {
		t.Fatalf("message = %q", msg)
	}
	if msg := domain.PublicMessage(domain.Validationf("email", "is required")); msg != "email: is required" {
		t.Fatalf("message = %q", msg)
	}
}

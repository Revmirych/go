// Package authn carries the authenticated identity through context.
//
// The gateway stores the raw bearer token and the user id in the request
// context; the token is forwarded to the ledger through gRPC metadata and the
// ledger re-verifies it, so the ledger never trusts a caller-supplied user id.
package authn

import "context"

type contextKey string

const (
	tokenKey  contextKey = "spendwise.token"
	userIDKey contextKey = "spendwise.user_id"
	emailKey  contextKey = "spendwise.email"
)

// WithToken stores the raw bearer token in the context.
func WithToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, tokenKey, token)
}

// TokenFromContext returns the raw bearer token stored in the context.
func TokenFromContext(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(tokenKey).(string)
	return v, ok && v != ""
}

// WithUserID stores the authenticated user id in the context.
func WithUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, userIDKey, userID)
}

// UserIDFromContext returns the authenticated user id stored in the context.
func UserIDFromContext(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(userIDKey).(string)
	return v, ok && v != ""
}

// WithEmail stores the authenticated e-mail in the context.
func WithEmail(ctx context.Context, email string) context.Context {
	return context.WithValue(ctx, emailKey, email)
}

// EmailFromContext returns the authenticated e-mail stored in the context.
func EmailFromContext(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(emailKey).(string)
	return v, ok && v != ""
}

// MustUserID returns the user id or an empty string when it is absent.
func MustUserID(ctx context.Context) string {
	v, _ := UserIDFromContext(ctx)
	return v
}

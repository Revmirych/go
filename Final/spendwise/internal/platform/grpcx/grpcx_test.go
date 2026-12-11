package grpcx_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/spendwise/spendwise/internal/platform/authn"
	"github.com/spendwise/spendwise/internal/platform/grpcerr"
	"github.com/spendwise/spendwise/internal/platform/grpcx"
	"github.com/spendwise/spendwise/internal/platform/jwt"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type fakeVerifier struct {
	identity jwt.Identity
	err      error
}

func (f fakeVerifier) Verify(string) (jwt.Identity, error) { return f.identity, f.err }

func incomingContext(token string) context.Context {
	if token == "" {
		return context.Background()
	}
	md := metadata.Pairs(grpcx.MetadataAuthorization, "Bearer "+token)
	return metadata.NewIncomingContext(context.Background(), md)
}

func TestUnaryAuthAllowsValidToken(t *testing.T) {
	t.Parallel()

	interceptor := grpcx.UnaryAuth(fakeVerifier{identity: jwt.Identity{UserID: "user-1", Email: "u@example.com"}})
	info := &grpc.UnaryServerInfo{FullMethod: "/ledger.v1.LedgerService/ListBudgets"}

	var seen string
	handler := func(ctx context.Context, _ any) (any, error) {
		seen = authn.MustUserID(ctx)
		return "ok", nil
	}

	resp, err := interceptor(incomingContext("token"), nil, info, handler)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != "ok" || seen != "user-1" {
		t.Fatalf("resp = %v, user = %q", resp, seen)
	}
}

func TestUnaryAuthRejectsMissingToken(t *testing.T) {
	t.Parallel()

	interceptor := grpcx.UnaryAuth(fakeVerifier{})
	info := &grpc.UnaryServerInfo{FullMethod: "/ledger.v1.LedgerService/ListBudgets"}
	handler := func(context.Context, any) (any, error) { t.Fatal("handler must not run"); return nil, nil }

	_, err := interceptor(context.Background(), nil, info, handler)
	detail := grpcerr.Parse(err)
	if detail.Code != codes.Unauthenticated || detail.Reason != "unauthorized" {
		t.Fatalf("detail = %+v", detail)
	}
}

func TestUnaryAuthRejectsInvalidToken(t *testing.T) {
	t.Parallel()

	interceptor := grpcx.UnaryAuth(fakeVerifier{err: errors.New("bad signature")})
	info := &grpc.UnaryServerInfo{FullMethod: "/ledger.v1.LedgerService/CreateTransaction"}
	handler := func(context.Context, any) (any, error) { return nil, nil }

	_, err := interceptor(incomingContext("token"), nil, info, handler)
	if grpcerr.Parse(err).Code != codes.Unauthenticated {
		t.Fatalf("code = %s", status.Code(err))
	}
}

func TestUnaryAuthSkipsPublicAndHealthMethods(t *testing.T) {
	t.Parallel()

	interceptor := grpcx.UnaryAuth(fakeVerifier{}, "/ledger.v1.LedgerService/Ping")
	called := 0
	handler := func(context.Context, any) (any, error) { called++; return "ok", nil }

	for _, method := range []string{"/ledger.v1.LedgerService/Ping", "/grpc.health.v1.Health/Check"} {
		info := &grpc.UnaryServerInfo{FullMethod: method}
		if _, err := interceptor(context.Background(), nil, info, handler); err != nil {
			t.Fatalf("%s: unexpected error: %v", method, err)
		}
	}
	if called != 2 {
		t.Fatalf("handler calls = %d, want 2", called)
	}
}

func TestTokenFromIncoming(t *testing.T) {
	t.Parallel()

	if _, ok := grpcx.TokenFromIncoming(context.Background()); ok {
		t.Fatal("a context without metadata must not carry a token")
	}

	md := metadata.Pairs(grpcx.MetadataAuthorization, "token-123")
	ctx := metadata.NewIncomingContext(context.Background(), md)
	token, ok := grpcx.TokenFromIncoming(ctx)
	if !ok || token != "token-123" {
		t.Fatalf("token = %q, ok = %v", token, ok)
	}

	empty := metadata.NewIncomingContext(context.Background(), metadata.Pairs(grpcx.MetadataAuthorization, "Bearer "))
	if _, ok := grpcx.TokenFromIncoming(empty); ok {
		t.Fatal("an empty bearer value must be rejected")
	}
}

func TestUnaryRecovery(t *testing.T) {
	t.Parallel()

	interceptor := grpcx.UnaryRecovery(discardLogger())
	info := &grpc.UnaryServerInfo{FullMethod: "/ledger.v1.LedgerService/GetSummary"}
	handler := func(context.Context, any) (any, error) { panic("boom") }

	_, err := interceptor(context.Background(), nil, info, handler)
	if status.Code(err) != codes.Internal {
		t.Fatalf("code = %s, want Internal", status.Code(err))
	}
}

func TestUnaryLogging(t *testing.T) {
	t.Parallel()

	interceptor := grpcx.UnaryLogging(discardLogger())
	info := &grpc.UnaryServerInfo{FullMethod: "/ledger.v1.LedgerService/Ping"}

	handler := func(ctx context.Context, _ any) (any, error) {
		return "ok", nil
	}
	if _, err := interceptor(context.Background(), nil, info, handler); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	failing := func(context.Context, any) (any, error) {
		return nil, status.Error(codes.NotFound, "missing")
	}
	if _, err := interceptor(context.Background(), nil, info, failing); status.Code(err) != codes.NotFound {
		t.Fatalf("the error must be passed through, got %v", err)
	}

	ctx := authn.WithUserID(context.Background(), "user-1")
	if _, err := interceptor(ctx, nil, info, handler); err != nil {
		t.Fatalf("unexpected error with user: %v", err)
	}
	_ = time.Now
}

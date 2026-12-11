package grpcserver

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"
	"time"

	authv1 "github.com/spendwise/spendwise/gen/go/auth/v1"
	"github.com/spendwise/spendwise/internal/auth/domain"
	"github.com/spendwise/spendwise/internal/platform/grpcerr"
)

func TestToStatusMapping(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		err    error
		code   codes.Code
		reason string
	}{
		{name: "validation", err: domain.Validationf("email", "is required"), code: codes.InvalidArgument, reason: domain.CodeValidation},
		{name: "not found", err: domain.ErrNotFound, code: codes.NotFound, reason: domain.CodeNotFound},
		{name: "duplicate", err: domain.ErrUserExists, code: codes.AlreadyExists, reason: domain.CodeUserExists},
		{name: "bad credentials", err: domain.ErrInvalidCredentials, code: codes.Unauthenticated, reason: domain.CodeInvalidCredentials},
		{name: "unauthorized", err: domain.ErrUnauthorized, code: codes.Unauthenticated, reason: domain.CodeUnauthorized},
		{name: "internal", err: domain.ErrInternal, code: codes.Internal, reason: domain.CodeInternal},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			detail := grpcerr.Parse(toStatus(tc.err))
			if detail.Code != tc.code {
				t.Fatalf("code = %s, want %s", detail.Code, tc.code)
			}
			if detail.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", detail.Reason, tc.reason)
			}
		})
	}
}

func TestToStatusCanceledAndNil(t *testing.T) {
	t.Parallel()

	if got := grpcerr.Parse(toStatus(context.Canceled)).Code; got != codes.Canceled {
		t.Fatalf("code = %s, want Canceled", got)
	}
	if got := grpcerr.Parse(toStatus(context.DeadlineExceeded)).Code; got != codes.DeadlineExceeded {
		t.Fatalf("code = %s, want DeadlineExceeded", got)
	}
	if err := toStatus(nil); err != nil {
		t.Fatalf("nil must map to nil, got %v", err)
	}
}

func TestUserToProto(t *testing.T) {
	t.Parallel()

	created := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	user := userToProto(domain.User{ID: "u-1", Email: "user@example.com", Name: "Иван", CreatedAt: created})
	if user.GetId() != "u-1" || user.GetEmail() != "user@example.com" {
		t.Fatalf("user = %+v", user)
	}
	if user.GetCreatedAt() == nil || !user.GetCreatedAt().AsTime().Equal(created) {
		t.Fatalf("created_at = %v", user.GetCreatedAt())
	}

	empty := userToProto(domain.User{ID: "u-2"})
	if empty.GetCreatedAt() != nil {
		t.Fatal("a zero time must not be serialised")
	}
}

func TestPing(t *testing.T) {
	t.Parallel()

	server := New(nil, "test")
	resp, err := server.Ping(context.Background(), &authv1.PingRequest{})
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if resp.GetStatus() != "ok" || resp.GetService() != "auth" || resp.GetVersion() != "test" {
		t.Fatalf("resp = %+v", resp)
	}
	if resp.GetServerTime() == nil || resp.GetServerTime().AsTime().IsZero() {
		t.Fatal("server_time must be set")
	}
	_ = timestamppb.Now()
}

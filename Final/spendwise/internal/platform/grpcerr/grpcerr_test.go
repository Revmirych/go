package grpcerr_test

import (
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/spendwise/spendwise/internal/platform/grpcerr"
)

func TestErrorRoundTrip(t *testing.T) {
	t.Parallel()

	metadata := map[string]string{"category": "Продукты", "limit": "15000.00"}
	err := grpcerr.Error(grpcerr.KindConflict, "budget_exceeded", "budget exceeded", metadata)
	if err == nil {
		t.Fatal("Error must return a status error")
	}

	detail := grpcerr.Parse(err)
	if detail.Code != codes.FailedPrecondition {
		t.Fatalf("code = %s, want FailedPrecondition", detail.Code)
	}
	if detail.Reason != "budget_exceeded" {
		t.Fatalf("reason = %q", detail.Reason)
	}
	if detail.Message != "budget exceeded" {
		t.Fatalf("message = %q", detail.Message)
	}
	if !detail.HasInfo {
		t.Fatal("the structured detail must be present")
	}
	if detail.Metadata["category"] != "Продукты" {
		t.Fatalf("metadata = %v", detail.Metadata)
	}
}

func TestParseFallsBackToCode(t *testing.T) {
	t.Parallel()

	detail := grpcerr.Parse(status.Error(codes.NotFound, "no rows"))
	if detail.Reason != "not_found" {
		t.Fatalf("reason = %q, want the code based fallback", detail.Reason)
	}
	if detail.HasInfo {
		t.Fatal("plain status errors must not report a structured detail")
	}

	plain := grpcerr.Parse(errors.New("boom"))
	if plain.Reason != "internal_error" || plain.Message != "boom" {
		t.Fatalf("detail = %+v", plain)
	}

	if got := grpcerr.Parse(nil); got.Code != codes.OK {
		t.Fatalf("Parse(nil) code = %s", got.Code)
	}
}

func TestKindMapping(t *testing.T) {
	t.Parallel()

	cases := []struct {
		kind grpcerr.Kind
		code codes.Code
	}{
		{grpcerr.KindValidation, codes.InvalidArgument},
		{grpcerr.KindNotFound, codes.NotFound},
		{grpcerr.KindAlreadyExists, codes.AlreadyExists},
		{grpcerr.KindUnauthenticated, codes.Unauthenticated},
		{grpcerr.KindPermissionDenied, codes.PermissionDenied},
		{grpcerr.KindConflict, codes.FailedPrecondition},
		{grpcerr.KindCanceled, codes.Canceled},
		{grpcerr.KindUnavailable, codes.Unavailable},
		{grpcerr.KindResourceExhausted, codes.ResourceExhausted},
		{grpcerr.KindInternal, codes.Internal},
	}
	for _, tc := range cases {
		if got := grpcerr.Code(tc.kind); got != tc.code {
			t.Fatalf("Code(%d) = %s, want %s", tc.kind, got, tc.code)
		}
	}
}

func TestReasonFromCode(t *testing.T) {
	t.Parallel()

	cases := map[codes.Code]string{
		codes.InvalidArgument:    "validation_error",
		codes.NotFound:           "not_found",
		codes.AlreadyExists:      "already_exists",
		codes.Unauthenticated:    "unauthorized",
		codes.PermissionDenied:   "forbidden",
		codes.FailedPrecondition: "conflict",
		codes.Canceled:           "canceled",
		codes.DeadlineExceeded:   "timeout",
		codes.ResourceExhausted:  "rate_limited",
		codes.Unavailable:        "unavailable",
		codes.Internal:           "internal_error",
		codes.Unknown:            "internal_error",
	}
	for code, want := range cases {
		if got := grpcerr.ReasonFromCode(code); got != want {
			t.Fatalf("ReasonFromCode(%s) = %q, want %q", code, got, want)
		}
	}

	if !grpcerr.IsNotFound(status.Error(codes.NotFound, "x")) {
		t.Fatal("IsNotFound must detect NotFound")
	}
	if grpcerr.IsNotFound(errors.New("x")) {
		t.Fatal("IsNotFound must ignore non-status errors")
	}
}

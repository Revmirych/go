// Package grpcerr translates between transport-agnostic error kinds and gRPC
// status errors, and back.
//
// The machine readable reason ("budget_exceeded", "validation_error", ...) and
// the structured metadata travel inside a google.rpc.ErrorInfo detail, so the
// gateway can rebuild the unified JSON error envelope without string parsing.
package grpcerr

import (
	"fmt"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Kind classifies an application error independently of the transport.
type Kind int

const (
	KindInternal Kind = iota
	KindValidation
	KindNotFound
	KindAlreadyExists
	KindUnauthenticated
	KindPermissionDenied
	KindConflict
	KindCanceled
	KindUnavailable
	KindResourceExhausted
)

// Domain is attached to every ErrorInfo detail.
const Domain = "spendwise"

// Code maps a Kind to a gRPC code.
func Code(k Kind) codes.Code {
	switch k {
	case KindValidation:
		return codes.InvalidArgument
	case KindNotFound:
		return codes.NotFound
	case KindAlreadyExists:
		return codes.AlreadyExists
	case KindUnauthenticated:
		return codes.Unauthenticated
	case KindPermissionDenied:
		return codes.PermissionDenied
	case KindConflict:
		return codes.FailedPrecondition
	case KindCanceled:
		return codes.Canceled
	case KindUnavailable:
		return codes.Unavailable
	case KindResourceExhausted:
		return codes.ResourceExhausted
	default:
		return codes.Internal
	}
}

// Error builds a gRPC status error carrying reason and metadata.
func Error(k Kind, reason, message string, metadata map[string]string) error {
	st := status.New(Code(k), message)
	if reason == "" {
		reason = "internal_error"
	}
	info := &errdetails.ErrorInfo{
		Reason:   reason,
		Domain:   Domain,
		Metadata: metadata,
	}
	withDetails, err := st.WithDetails(info)
	if err != nil {
		return st.Err()
	}
	return withDetails.Err()
}

// Detail is the parsed form of an ErrorInfo-carrying gRPC error.
type Detail struct {
	Code     codes.Code
	Reason   string
	Message  string
	Metadata map[string]string
	// HasInfo reports whether a structured detail was present.
	HasInfo bool
}

// Parse extracts the structured detail of an error returned by a Spendwise
// gRPC service. It never returns nil.
func Parse(err error) Detail {
	if err == nil {
		return Detail{Code: codes.OK}
	}

	st, ok := status.FromError(err)
	if !ok {
		return Detail{
			Code:    codes.Unknown,
			Reason:  "internal_error",
			Message: err.Error(),
		}
	}

	detail := Detail{
		Code:    st.Code(),
		Message: st.Message(),
		Reason:  ReasonFromCode(st.Code()),
	}
	for _, any := range st.Details() {
		info, ok := any.(*errdetails.ErrorInfo)
		if !ok {
			continue
		}
		detail.HasInfo = true
		if info.Reason != "" {
			detail.Reason = info.Reason
		}
		if len(info.Metadata) > 0 {
			detail.Metadata = info.Metadata
		}
	}
	return detail
}

// ReasonFromCode is the fallback mapping used when a peer does not attach
// ErrorInfo details (for example a plain gRPC framework error).
func ReasonFromCode(code codes.Code) string {
	switch code {
	case codes.InvalidArgument:
		return "validation_error"
	case codes.NotFound:
		return "not_found"
	case codes.AlreadyExists:
		return "already_exists"
	case codes.Unauthenticated:
		return "unauthorized"
	case codes.PermissionDenied:
		return "forbidden"
	case codes.FailedPrecondition:
		return "conflict"
	case codes.Canceled:
		return "canceled"
	case codes.DeadlineExceeded:
		return "timeout"
	case codes.ResourceExhausted:
		return "rate_limited"
	case codes.Unavailable:
		return "unavailable"
	default:
		return "internal_error"
	}
}

// IsNotFound reports whether the error is a gRPC NotFound.
func IsNotFound(err error) bool {
	if err == nil {
		return false
	}
	st, ok := status.FromError(err)
	return ok && st.Code() == codes.NotFound
}

// Wrap annotates an error with a message while keeping its kind.
func Wrap(err error, format string, args ...any) error {
	return fmt.Errorf(format+": %w", append(args, err)...)
}

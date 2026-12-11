// Package grpcx holds the gRPC interceptors shared by the ledger and auth
// servers (authentication, logging, panic recovery).
package grpcx

import (
	"context"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/spendwise/spendwise/internal/platform/authn"
	"github.com/spendwise/spendwise/internal/platform/grpcerr"
	"github.com/spendwise/spendwise/internal/platform/jwt"
)

// MetadataAuthorization is the metadata key carrying the bearer token.
const MetadataAuthorization = "authorization"

// TokenVerifier verifies a raw JWT. *jwt.Manager satisfies it.
type TokenVerifier interface {
	Verify(raw string) (jwt.Identity, error)
}

// UnaryAuth verifies the JWT of every call except the ones listed in
// skipMethods ("/ledger.v1.LedgerService/Ping") and the standard gRPC health
// service used by the container healthcheck.
//
// The identity is put into the context, so handlers never accept a user id
// from the payload: a caller cannot act on behalf of another user.
func UnaryAuth(verifier TokenVerifier, skipMethods ...string) grpc.UnaryServerInterceptor {
	skip := make(map[string]struct{}, len(skipMethods))
	for _, m := range skipMethods {
		skip[m] = struct{}{}
	}

	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if _, ok := skip[info.FullMethod]; ok || isHealthCheck(info.FullMethod) {
			return handler(ctx, req)
		}

		token, ok := TokenFromIncoming(ctx)
		if !ok {
			return nil, grpcerr.Error(grpcerr.KindUnauthenticated, "unauthorized", "authorization token is missing", nil)
		}
		identity, err := verifier.Verify(token)
		if err != nil {
			return nil, grpcerr.Error(grpcerr.KindUnauthenticated, "unauthorized", "authorization token is invalid", nil)
		}

		ctx = authn.WithToken(ctx, token)
		ctx = authn.WithUserID(ctx, identity.UserID)
		ctx = authn.WithEmail(ctx, identity.Email)
		return handler(ctx, req)
	}
}

// TokenFromIncoming reads the bearer token from the incoming metadata.
func TokenFromIncoming(ctx context.Context) (string, bool) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", false
	}
	values := md.Get(MetadataAuthorization)
	if len(values) == 0 {
		return "", false
	}

	raw := strings.TrimSpace(values[0])
	if len(raw) >= len("bearer") && strings.EqualFold(raw[:len("bearer")], "bearer") {
		raw = strings.TrimSpace(raw[len("bearer"):])
	}
	if raw == "" {
		return "", false
	}
	return raw, true
}

// healthPrefix is the full-method prefix of the standard gRPC health service.
const healthPrefix = "/grpc.health.v1.Health/"

// isHealthCheck reports whether the method belongs to the gRPC health service.
func isHealthCheck(method string) bool {
	return strings.HasPrefix(method, healthPrefix)
}

// UnaryRecovery turns a panic into codes.Internal instead of killing the
// whole process.
func UnaryRecovery(log *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if r := recover(); r != nil {
				log.Error("panic recovered in grpc handler",
					slog.String("method", info.FullMethod),
					slog.Any("panic", r),
					slog.String("stack", string(debug.Stack())),
				)
				err = status.Error(codes.Internal, "internal error")
			}
		}()
		return handler(ctx, req)
	}
}

// UnaryLogging logs method, duration and status of every call.
func UnaryLogging(log *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := handler(ctx, req)

		code := codes.OK
		if err != nil {
			if st, ok := status.FromError(err); ok {
				code = st.Code()
			} else {
				code = codes.Unknown
			}
		}
		attrs := []any{
			slog.String("method", info.FullMethod),
			slog.String("code", code.String()),
			slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000.0),
		}
		if userID, ok := authn.UserIDFromContext(ctx); ok {
			attrs = append(attrs, slog.String("user_id", userID))
		}
		if err != nil && code != codes.Unauthenticated {
			attrs = append(attrs, slog.String("error", err.Error()))
		}

		if code == codes.OK {
			log.Info("grpc request", attrs...)
		} else if code == codes.Internal || code == codes.Unavailable {
			log.Error("grpc request failed", attrs...)
		} else {
			log.Warn("grpc request rejected", attrs...)
		}
		return resp, err
	}
}

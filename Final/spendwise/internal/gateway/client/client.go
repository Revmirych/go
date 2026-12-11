// Package client dials the gRPC services used by the gateway.
package client

import (
	"context"
	"log/slog"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	authv1 "github.com/spendwise/spendwise/gen/go/auth/v1"
	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
	"github.com/spendwise/spendwise/internal/platform/authn"
)

// Options configures the clients.
type Options struct {
	LedgerAddr string
	AuthAddr   string
	Logger     *slog.Logger
	// Timeout is applied to every unary call.
	Timeout time.Duration
}

// Clients bundles the gRPC stubs and their connections.
type Clients struct {
	Ledger ledgerv1.LedgerServiceClient
	Auth   authv1.AuthServiceClient

	ledgerConn *grpc.ClientConn
	authConn   *grpc.ClientConn
}

// Dial creates lazily connected clients: the gateway starts even when the
// gRPC services are still booting, and /health reports their state.
func Dial(opts Options) (*Clients, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 15 * time.Second
	}

	dialOptions := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithPerRPCCredentials(bearerCredentials{}),
		grpc.WithChainUnaryInterceptor(loggingInterceptor(opts.Logger, opts.Timeout)),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(8 << 20)),
		// Fail fast when a service is gone: a single connect attempt is
		// bounded, so an unavailable ledger turns into an immediate 503
		// instead of an HTTP timeout.
		grpc.WithConnectParams(grpc.ConnectParams{
			MinConnectTimeout: 3 * time.Second,
			Backoff: backoff.Config{
				BaseDelay:  300 * time.Millisecond,
				Multiplier: 1.6,
				Jitter:     0.2,
				MaxDelay:   5 * time.Second,
			},
		}),
	}

	ledgerConn, err := grpc.NewClient(opts.LedgerAddr, dialOptions...)
	if err != nil {
		return nil, err
	}
	authConn, err := grpc.NewClient(opts.AuthAddr, dialOptions...)
	if err != nil {
		_ = ledgerConn.Close()
		return nil, err
	}

	return &Clients{
		Ledger:     ledgerv1.NewLedgerServiceClient(ledgerConn),
		Auth:       authv1.NewAuthServiceClient(authConn),
		ledgerConn: ledgerConn,
		authConn:   authConn,
	}, nil
}

// Close closes both connections.
func (c *Clients) Close() error {
	var firstErr error
	if c.ledgerConn != nil {
		if err := c.ledgerConn.Close(); err != nil {
			firstErr = err
		}
	}
	if c.authConn != nil {
		if err := c.authConn.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// bearerCredentials forwards the end-user JWT to the gRPC services, which
// re-verify it and derive the user id themselves.
type bearerCredentials struct{}

func (bearerCredentials) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	token, ok := authn.TokenFromContext(ctx)
	if !ok {
		return nil, nil
	}
	return map[string]string{"authorization": "Bearer " + token}, nil
}

func (bearerCredentials) RequireTransportSecurity() bool { return false }

// loggingInterceptor logs every outbound call and enforces a timeout.
func loggingInterceptor(log *slog.Logger, timeout time.Duration) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}

		start := time.Now()
		err := invoker(ctx, method, req, reply, cc, opts...)
		attrs := []any{
			slog.String("method", method),
			slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000.0),
		}
		if md, ok := metadata.FromOutgoingContext(ctx); ok && len(md.Get("authorization")) > 0 {
			attrs = append(attrs, slog.Bool("authenticated", true))
		}
		if err != nil {
			attrs = append(attrs, slog.String("error", err.Error()))
			log.Warn("grpc call failed", attrs...)
			return err
		}
		log.Info("grpc call", attrs...)
		return nil
	}
}

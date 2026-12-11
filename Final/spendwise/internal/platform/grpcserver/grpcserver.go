// Package grpcserver runs a gRPC server with health checking and graceful
// shutdown.
package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

// Options configures Run.
type Options struct {
	Addr            string
	Logger          *slog.Logger
	ServerOptions   []grpc.ServerOption
	Register        func(*grpc.Server)
	ShutdownTimeout time.Duration
}

// Run listens, serves and stops gracefully when ctx is cancelled.
func Run(ctx context.Context, o Options) error {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.ShutdownTimeout <= 0 {
		o.ShutdownTimeout = 10 * time.Second
	}

	listener, err := net.Listen("tcp", o.Addr)
	if err != nil {
		return fmt.Errorf("grpc: listen on %s: %w", o.Addr, err)
	}

	server := grpc.NewServer(o.ServerOptions...)

	healthServer := health.NewServer()
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, healthServer)

	if o.Register != nil {
		o.Register(server)
	}

	errCh := make(chan error, 1)
	go func() {
		o.Logger.Info("grpc server listening", slog.String("addr", o.Addr))
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, grpc.ErrServerStopped) {
			errCh <- serveErr
		}
	}()

	select {
	case serveErr := <-errCh:
		return fmt.Errorf("grpc: serve: %w", serveErr)
	case <-ctx.Done():
	}

	o.Logger.Info("grpc server shutting down")
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)

	stopped := make(chan struct{})
	go func() {
		server.GracefulStop()
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(o.ShutdownTimeout):
		o.Logger.Warn("grpc graceful shutdown timed out, forcing stop")
		server.Stop()
	}
	return nil
}

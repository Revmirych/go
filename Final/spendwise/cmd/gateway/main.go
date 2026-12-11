// Command gateway exposes the public HTTP API used by Google Sheets and other
// clients. It authenticates requests with JWT, validates the payload and
// proxies everything to the ledger/auth gRPC services.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spendwise/spendwise/internal/gateway/client"
	"github.com/spendwise/spendwise/internal/gateway/httpapi"
	"github.com/spendwise/spendwise/internal/platform/config"
	"github.com/spendwise/spendwise/internal/platform/jwt"
	"github.com/spendwise/spendwise/internal/platform/logger"
)

func main() {
	cfg := config.Load()
	log := logger.New(cfg.LogLevel, "gateway", cfg.Version)

	if err := cfg.Validate(config.RoleGateway); err != nil {
		log.Error("configuration error", slog.String("error", err.Error()))
		os.Exit(1)
	}

	if err := run(cfg, log); err != nil {
		log.Error("gateway stopped with an error", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func run(cfg config.Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	tokens, err := jwt.NewManager(cfg.JWT.Secret, cfg.JWT.Issuer, cfg.JWT.TTL)
	if err != nil {
		return err
	}

	clients, err := client.Dial(client.Options{
		LedgerAddr: cfg.GRPC.LedgerAddr,
		AuthAddr:   cfg.GRPC.AuthAddr,
		Logger:     log,
		Timeout:    cfg.GRPC.CallTimeout,
	})
	if err != nil {
		return err
	}
	defer func() { _ = clients.Close() }()

	api := httpapi.New(httpapi.Deps{
		Ledger:      clients.Ledger,
		Auth:        clients.Auth,
		Tokens:      tokens,
		Logger:      log,
		Version:     cfg.Version,
		OpenAPIPath: cfg.OpenAPISpec,
		CORSOrigins: cfg.CORSOrigins,
	})

	server := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           api,
		ReadTimeout:       cfg.ReadTimeout,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("http server listening",
			slog.String("addr", cfg.HTTP.Addr),
			slog.String("ledger", cfg.GRPC.LedgerAddr),
			slog.String("auth", cfg.GRPC.AuthAddr),
		)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
	}

	log.Info("http server shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTime)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

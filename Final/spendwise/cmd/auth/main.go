// Command auth runs the authentication gRPC server: registration, login and
// JWT issuance/validation.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"

	authv1 "github.com/spendwise/spendwise/gen/go/auth/v1"
	"github.com/spendwise/spendwise/internal/auth/password"
	authpostgres "github.com/spendwise/spendwise/internal/auth/repository/postgres"
	authservice "github.com/spendwise/spendwise/internal/auth/service"
	authgrpc "github.com/spendwise/spendwise/internal/auth/transport/grpc"
	"github.com/spendwise/spendwise/internal/platform/config"
	"github.com/spendwise/spendwise/internal/platform/grpcserver"
	"github.com/spendwise/spendwise/internal/platform/grpcx"
	"github.com/spendwise/spendwise/internal/platform/jwt"
	"github.com/spendwise/spendwise/internal/platform/logger"
	"github.com/spendwise/spendwise/internal/platform/postgres"
)

func main() {
	cfg := config.Load()
	log := logger.New(cfg.LogLevel, "auth", cfg.Version)

	// Container healthcheck mode: `auth -healthcheck` exits 0 when the gRPC
	// health service answers SERVING.
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		if err := grpcserver.CheckHealth(context.Background(), cfg.GRPC.Addr); err != nil {
			log.Error("healthcheck failed", slog.String("error", err.Error()))
			os.Exit(1)
		}
		os.Exit(0)
	}

	if err := cfg.Validate(config.RoleAuth); err != nil {
		log.Error("configuration error", slog.String("error", err.Error()))
		os.Exit(1)
	}

	if err := run(cfg, log); err != nil {
		log.Error("auth stopped with an error", slog.String("error", err.Error()))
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

	pool, err := postgres.NewPool(ctx, cfg.Database.URL, cfg.Database.MaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()
	log.Info("connected to postgres")

	svc, err := authservice.New(authservice.Options{
		Users:  authpostgres.NewUserRepository(pool),
		Hasher: password.NewBcrypt(bcrypt.DefaultCost),
		Tokens: tokens,
		Logger: log,
	})
	if err != nil {
		return err
	}

	server := authgrpc.New(svc, cfg.Version)

	return grpcserver.Run(ctx, grpcserver.Options{
		Addr:   cfg.GRPC.Addr,
		Logger: log,
		ServerOptions: []grpc.ServerOption{
			grpc.ChainUnaryInterceptor(
				grpcx.UnaryRecovery(log),
				grpcx.UnaryLogging(log),
				grpcx.UnaryAuth(tokens,
					"/auth.v1.AuthService/Ping",
					"/auth.v1.AuthService/Register",
					"/auth.v1.AuthService/Login",
					"/auth.v1.AuthService/ValidateToken",
				),
			),
			grpc.MaxRecvMsgSize(1 << 20),
		},
		Register: func(s *grpc.Server) {
			authv1.RegisterAuthServiceServer(s, server)
		},
		ShutdownTimeout: cfg.ShutdownTime,
	})
}

// Command ledger runs the ledger gRPC server: transactions, budgets, the
// budget rule, CSV import/export, reports and the Redis report cache.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"

	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
	ledgerpostgres "github.com/spendwise/spendwise/internal/ledger/repository/postgres"
	"github.com/spendwise/spendwise/internal/ledger/repository/rediscache"
	"github.com/spendwise/spendwise/internal/ledger/service"
	ledgergrpc "github.com/spendwise/spendwise/internal/ledger/transport/grpc"
	"github.com/spendwise/spendwise/internal/platform/clock"
	"github.com/spendwise/spendwise/internal/platform/config"
	"github.com/spendwise/spendwise/internal/platform/grpcserver"
	"github.com/spendwise/spendwise/internal/platform/grpcx"
	"github.com/spendwise/spendwise/internal/platform/jwt"
	"github.com/spendwise/spendwise/internal/platform/logger"
	"github.com/spendwise/spendwise/internal/platform/postgres"
	platformredis "github.com/spendwise/spendwise/internal/platform/redis"
)

func main() {
	cfg := config.Load()
	log := logger.New(cfg.LogLevel, "ledger", cfg.Version)

	// Container healthcheck mode: `ledger -healthcheck` exits 0 when the
	// gRPC health service answers SERVING.
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		if err := grpcserver.CheckHealth(context.Background(), cfg.GRPC.Addr); err != nil {
			log.Error("healthcheck failed", slog.String("error", err.Error()))
			os.Exit(1)
		}
		os.Exit(0)
	}

	if err := cfg.Validate(config.RoleLedger); err != nil {
		log.Error("configuration error", slog.String("error", err.Error()))
		os.Exit(1)
	}

	if err := run(cfg, log); err != nil {
		log.Error("ledger stopped with an error", slog.String("error", err.Error()))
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

	redisClient, err := platformredis.NewClient(ctx, cfg.Redis)
	if err != nil {
		return err
	}
	defer func() { _ = redisClient.Close() }()
	log.Info("connected to redis", slog.String("addr", cfg.Redis.Addr))

	cache := rediscache.New(redisClient, cfg.Redis.ReportCacheTTL, log)

	svc, err := service.New(service.Options{
		Transactions: ledgerpostgres.NewTransactionRepository(pool),
		Budgets:      ledgerpostgres.NewBudgetRepository(pool),
		Cache:        cache,
		Clock:        clock.System{},
		Logger:       log,
		CacheTTL:     cfg.Redis.ReportCacheTTL,
		BulkWorkers:  cfg.Bulk.Workers,
		BulkMaxItems: cfg.Bulk.MaxItems,
		CSVMaxBytes:  cfg.CSVMaxBytes,
	})
	if err != nil {
		return err
	}

	server := ledgergrpc.New(svc, cfg.Version)

	return grpcserver.Run(ctx, grpcserver.Options{
		Addr:   cfg.GRPC.Addr,
		Logger: log,
		ServerOptions: []grpc.ServerOption{
			grpc.ChainUnaryInterceptor(
				grpcx.UnaryRecovery(log),
				grpcx.UnaryLogging(log),
				grpcx.UnaryAuth(tokens, "/ledger.v1.LedgerService/Ping"),
			),
			grpc.MaxRecvMsgSize(8 << 20),
			grpc.MaxSendMsgSize(8 << 20),
		},
		Register: func(s *grpc.Server) {
			ledgerv1.RegisterLedgerServiceServer(s, server)
		},
		ShutdownTimeout: cfg.ShutdownTime,
	})
}

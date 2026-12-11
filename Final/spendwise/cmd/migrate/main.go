// Command migrate applies the embedded Goose migrations and exits.
//
// It is a separate process on purpose: docker compose runs it once before the
// ledger starts, and "make migrate" uses the same binary locally.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/spendwise/spendwise/internal/platform/config"
	"github.com/spendwise/spendwise/internal/platform/logger"
	"github.com/spendwise/spendwise/migrations"
)

func main() {
	command := flag.String("cmd", "up", "goose command: up, down, status, version, redo, reset")
	flag.Parse()

	cfg := config.Load()
	version := cfg.Version
	log := logger.New(cfg.LogLevel, "migrate", version)

	if err := cfg.Validate(config.RoleMigrate); err != nil {
		log.Error("configuration error", slog.String("error", err.Error()))
		os.Exit(1)
	}

	if err := run(*command, cfg, log); err != nil {
		log.Error("migration failed", slog.String("command", *command), slog.String("error", err.Error()))
		os.Exit(1)
	}
	log.Info("migrations finished", slog.String("command", *command))
}

func run(command string, cfg config.Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := sql.Open("pgx", cfg.Database.URL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}

	goose.SetBaseFS(migrations.FS)
	goose.SetLogger(gooseLogger{log: log})
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("set dialect: %w", err)
	}

	switch command {
	case "up":
		return goose.UpContext(ctx, db, ".")
	case "down":
		return goose.DownContext(ctx, db, ".")
	case "status":
		return goose.StatusContext(ctx, db, ".")
	case "version":
		v, err := goose.GetDBVersionContext(ctx, db)
		if err != nil {
			return err
		}
		log.Info("database version", slog.Int64("version", v))
		return nil
	case "redo":
		return goose.RedoContext(ctx, db, ".")
	case "reset":
		return goose.ResetContext(ctx, db, ".")
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

// gooseLogger adapts slog to the goose logger interface.
type gooseLogger struct{ log *slog.Logger }

func (g gooseLogger) Printf(format string, v ...any) {
	g.log.Info(fmt.Sprintf(format, v...))
}

func (g gooseLogger) Fatalf(format string, v ...any) {
	g.log.Error(fmt.Sprintf(format, v...))
	os.Exit(1)
}

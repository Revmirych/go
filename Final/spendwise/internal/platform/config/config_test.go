package config_test

import (
	"testing"
	"time"

	"github.com/spendwise/spendwise/internal/platform/config"
)

func TestLoadDefaults(t *testing.T) {
	// No t.Setenv here: defaults are checked on a clean environment.
	cfg := config.Load()
	if cfg.HTTP.Addr != ":8080" || cfg.GRPC.Addr != ":50051" {
		t.Fatalf("addresses = %q / %q", cfg.HTTP.Addr, cfg.GRPC.Addr)
	}
	if cfg.JWT.Issuer == "" || cfg.JWT.TTL <= 0 {
		t.Fatalf("jwt = %+v", cfg.JWT)
	}
	if cfg.Redis.ReportCacheTTL != 5*time.Minute {
		t.Fatalf("cache ttl = %v", cfg.Redis.ReportCacheTTL)
	}
	if cfg.Bulk.Workers != 4 || cfg.Bulk.MaxItems != 500 {
		t.Fatalf("bulk = %+v", cfg.Bulk)
	}
	if len(cfg.CORSOrigins) == 0 {
		t.Fatal("cors origins must have a default")
	}
}

func TestLoadFromEnvironment(t *testing.T) {
	t.Setenv("HTTP_ADDR", ":9090")
	t.Setenv("JWT_SECRET", "0123456789abcdef")
	t.Setenv("JWT_ISSUER", "custom")
	t.Setenv("JWT_TTL", "15m")
	t.Setenv("REPORT_CACHE_TTL", "90s")
	t.Setenv("BULK_WORKERS", "8")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://docs.google.com, https://example.com")

	cfg := config.Load()
	if cfg.HTTP.Addr != ":9090" {
		t.Fatalf("addr = %q", cfg.HTTP.Addr)
	}
	if cfg.JWT.Secret != "0123456789abcdef" || cfg.JWT.Issuer != "custom" || cfg.JWT.TTL != 15*time.Minute {
		t.Fatalf("jwt = %+v", cfg.JWT)
	}
	if cfg.Redis.ReportCacheTTL != 90*time.Second {
		t.Fatalf("ttl = %v", cfg.Redis.ReportCacheTTL)
	}
	if cfg.Bulk.Workers != 8 {
		t.Fatalf("workers = %d", cfg.Bulk.Workers)
	}
	if len(cfg.CORSOrigins) != 2 || cfg.CORSOrigins[0] != "https://docs.google.com" {
		t.Fatalf("origins = %v", cfg.CORSOrigins)
	}

	if err := cfg.Validate(config.RoleGateway); err != nil {
		t.Fatalf("gateway must be valid: %v", err)
	}
}

func TestValidateRequiresSecrets(t *testing.T) {
	t.Setenv("JWT_SECRET", "too-short")

	cfg := config.Load()
	if err := cfg.Validate(config.RoleGateway); err == nil {
		t.Fatal("a short JWT_SECRET must be rejected")
	}

	t.Setenv("JWT_SECRET", "0123456789abcdef")
	t.Setenv("DATABASE_URL", "")
	cfg = config.Load()
	if err := cfg.Validate(config.RoleLedger); err == nil {
		t.Fatal("the ledger requires DATABASE_URL")
	}
	if err := cfg.Validate(config.RoleAuth); err == nil {
		t.Fatal("auth requires DATABASE_URL")
	}
	if err := cfg.Validate(config.RoleMigrate); err == nil {
		t.Fatal("migrate requires DATABASE_URL")
	}
	if err := cfg.Validate(config.RoleGateway); err != nil {
		t.Fatalf("gateway must not need the database: %v", err)
	}

	t.Setenv("DATABASE_URL", "postgres://localhost/db")
	cfg = config.Load()
	if err := cfg.Validate(config.RoleLedger); err != nil {
		t.Fatalf("ledger must be valid: %v", err)
	}
}

func TestMustGet(t *testing.T) {
	t.Setenv("SPENDWISE_TEST_VALUE", "")
	if _, err := config.MustGet("SPENDWISE_TEST_VALUE"); err == nil {
		t.Fatal("an empty variable must be reported as missing")
	}

	t.Setenv("SPENDWISE_TEST_VALUE", "  value  ")
	got, err := config.MustGet("SPENDWISE_TEST_VALUE")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "value" {
		t.Fatalf("value = %q", got)
	}
}

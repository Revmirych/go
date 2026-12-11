// Package config loads all runtime configuration from environment variables.
//
// Nothing in this repository hard-codes secrets or connection strings: every
// value below can be overridden through the environment (see .env.example).
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Role identifies the binary that is being configured. It is used to decide
// which settings are mandatory for that process.
type Role string

const (
	RoleGateway Role = "gateway"
	RoleLedger  Role = "ledger"
	RoleAuth    Role = "auth"
	RoleMigrate Role = "migrate"
)

// Config is the complete configuration of a Spendwise process.
type Config struct {
	Env      string
	LogLevel string
	Version  string

	HTTP HTTP
	GRPC GRPC

	Database Database
	Redis    Redis
	JWT      JWT

	Bulk         Bulk
	CSVMaxBytes  int64
	OpenAPISpec  string
	CORSOrigins  []string
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	IdleTimeout  time.Duration
	ShutdownTime time.Duration
}

// HTTP holds the HTTP server settings of the gateway.
type HTTP struct {
	Addr string
}

// GRPC holds gRPC server and client settings.
type GRPC struct {
	Addr       string
	LedgerAddr string
	AuthAddr   string
	// CallTimeout bounds a single gateway → ledger/auth call.
	CallTimeout time.Duration
}

// Database holds PostgreSQL settings.
type Database struct {
	URL      string
	MaxConns int32
}

// Redis holds Redis settings including the report cache TTL.
type Redis struct {
	Addr           string
	Password       string
	DB             int
	ReportCacheTTL time.Duration
}

// JWT holds the shared token settings. The same secret is used by the auth
// service (issuer), the gateway (middleware) and the ledger (gRPC interceptor).
type JWT struct {
	Secret string
	Issuer string
	TTL    time.Duration
}

// Bulk holds the worker-pool settings of the bulk endpoint.
type Bulk struct {
	Workers  int
	MaxItems int
}

// Load reads the configuration from the environment and applies defaults.
func Load() Config {
	cfg := Config{
		Env:      envString("APP_ENV", "local"),
		LogLevel: envString("LOG_LEVEL", "info"),
		Version:  envString("VERSION", "dev"),
		HTTP: HTTP{
			Addr: envString("HTTP_ADDR", ":8080"),
		},
		GRPC: GRPC{
			Addr:        envString("GRPC_ADDR", ":50051"),
			LedgerAddr:  envString("GRPC_LEDGER_ADDR", "localhost:50051"),
			AuthAddr:    envString("GRPC_AUTH_ADDR", "localhost:50052"),
			CallTimeout: envDuration("GRPC_CALL_TIMEOUT", 60*time.Second),
		},
		Database: Database{
			URL:      envString("DATABASE_URL", ""),
			MaxConns: int32(envInt("DB_MAX_CONNS", 10)),
		},
		Redis: Redis{
			Addr:           envString("REDIS_ADDR", "localhost:6379"),
			Password:       envString("REDIS_PASSWORD", ""),
			DB:             envInt("REDIS_DB", 0),
			ReportCacheTTL: envDuration("REPORT_CACHE_TTL", 5*time.Minute),
		},
		JWT: JWT{
			Secret: envString("JWT_SECRET", ""),
			Issuer: envString("JWT_ISSUER", "spendwise"),
			TTL:    envDuration("JWT_TTL", time.Hour),
		},
		Bulk: Bulk{
			Workers:  envInt("BULK_WORKERS", 4),
			MaxItems: envInt("BULK_MAX_ITEMS", 500),
		},
		CSVMaxBytes:  int64(envInt("CSV_MAX_BYTES", 5<<20)),
		OpenAPISpec:  envString("OPENAPI_SPEC_PATH", "api/openapi.yaml"),
		CORSOrigins:  envList("CORS_ALLOWED_ORIGINS", "*"),
		ReadTimeout:  envDuration("HTTP_READ_TIMEOUT", 10*time.Second),
		WriteTimeout: envDuration("HTTP_WRITE_TIMEOUT", 90*time.Second),
		IdleTimeout:  envDuration("HTTP_IDLE_TIMEOUT", 60*time.Second),
		ShutdownTime: envDuration("SHUTDOWN_TIMEOUT", 10*time.Second),
	}
	return cfg
}

// Validate checks that everything the given role needs is present.
func (c Config) Validate(role Role) error {
	var problems []string

	if len(strings.TrimSpace(c.JWT.Secret)) < 16 {
		problems = append(problems, "JWT_SECRET must be set and at least 16 characters long")
	}
	if strings.TrimSpace(c.JWT.Issuer) == "" {
		problems = append(problems, "JWT_ISSUER must not be empty")
	}
	if c.JWT.TTL <= 0 {
		problems = append(problems, "JWT_TTL must be positive")
	}

	switch role {
	case RoleGateway:
		if strings.TrimSpace(c.GRPC.LedgerAddr) == "" {
			problems = append(problems, "GRPC_LEDGER_ADDR must not be empty")
		}
		if strings.TrimSpace(c.GRPC.AuthAddr) == "" {
			problems = append(problems, "GRPC_AUTH_ADDR must not be empty")
		}
	case RoleLedger:
		if strings.TrimSpace(c.Database.URL) == "" {
			problems = append(problems, "DATABASE_URL must not be empty")
		}
		if strings.TrimSpace(c.Redis.Addr) == "" {
			problems = append(problems, "REDIS_ADDR must not be empty")
		}
		if c.Redis.ReportCacheTTL <= 0 {
			problems = append(problems, "REPORT_CACHE_TTL must be positive")
		}
		if c.Bulk.Workers <= 0 {
			problems = append(problems, "BULK_WORKERS must be positive")
		}
	case RoleAuth:
		if strings.TrimSpace(c.Database.URL) == "" {
			problems = append(problems, "DATABASE_URL must not be empty")
		}
	case RoleMigrate:
		if strings.TrimSpace(c.Database.URL) == "" {
			problems = append(problems, "DATABASE_URL must not be empty")
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("invalid configuration: %s", strings.Join(problems, "; "))
	}
	return nil
}

// ErrNoValue is returned by MustGet when a variable is required but missing.
var ErrNoValue = errors.New("environment variable is not set")

// MustGet returns the value of key or an error when it is empty.
func MustGet(key string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("%w: %s", ErrNoValue, key)
}

func envString(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

func envDuration(key string, def time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return def
	}
	return v
}

func envList(key, def string) []string {
	raw := envString(key, def)
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{def}
	}
	return out
}

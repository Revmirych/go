package rediscache_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/spendwise/spendwise/internal/ledger/domain"
	"github.com/spendwise/spendwise/internal/ledger/repository/rediscache"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestKeyFormat(t *testing.T) {
	t.Parallel()

	from := domain.MustParseDate("2026-03-01")
	to := domain.MustParseDate("2026-03-31")
	got := rediscache.Key("user-1", from, to)
	want := "spendwise:report:v1:user-1:2026-03-01:2026-03-31"
	if got != want {
		t.Fatalf("Key = %q, want %q", got, want)
	}
}

func TestNilClientDegradesGracefully(t *testing.T) {
	t.Parallel()

	cache := rediscache.New(nil, time.Minute, discardLogger())
	ctx := context.Background()
	from := domain.MustParseDate("2026-03-01")
	to := domain.MustParseDate("2026-03-31")

	if _, ok, err := cache.Get(ctx, "user-1", from, to); err != nil || ok {
		t.Fatalf("Get(nil client) = %v, %v", ok, err)
	}
	if err := cache.Set(ctx, "user-1", from, to, domain.Summary{}); err != nil {
		t.Fatalf("Set(nil client): %v", err)
	}
	if err := cache.Invalidate(ctx, "user-1"); err != nil {
		t.Fatalf("Invalidate(nil client): %v", err)
	}
	if cache.TTL() != time.Minute {
		t.Fatalf("TTL = %v", cache.TTL())
	}
}

func TestSummaryJSONRoundTrip(t *testing.T) {
	t.Parallel()

	summary := domain.Summary{
		From:             domain.MustParseDate("2026-03-01"),
		To:               domain.MustParseDate("2026-03-31"),
		Currency:         "RUB",
		TotalSpentMinor:  70_000,
		TotalIncomeMinor: 200_000,
		NetMinor:         130_000,
		BudgetLimitMinor: 75_000,
		BudgetSpentMinor: 67_000,
		BudgetUsage:      89.33,
		Categories: []domain.CategoryReport{
			{Category: "Продукты", SpentMinor: 42_000, LimitMinor: 50_000, RemainingMinor: 8_000, UsagePercent: 84, TransactionsCount: 4},
		},
		GeneratedAt: time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC),
	}

	raw, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var restored domain.Summary
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if restored.TotalSpentMinor != summary.TotalSpentMinor || restored.BudgetUsage != summary.BudgetUsage {
		t.Fatalf("restored = %+v", restored)
	}
	if len(restored.Categories) != 1 || restored.Categories[0].Category != "Продукты" {
		t.Fatalf("categories = %+v", restored.Categories)
	}
	if !restored.From.Equal(summary.From) {
		t.Fatalf("from = %s, want %s", restored.From, summary.From)
	}
}

func TestRedisOptionsAreAccepted(t *testing.T) {
	t.Parallel()

	// The cache must work with a client built from any valid options; the
	// actual Redis round-trip is exercised by the compose demo and requires a
	// live server, so it is not part of the unit suite.
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: 0})
	t.Cleanup(func() { _ = client.Close() })

	cache := rediscache.New(client, time.Minute, discardLogger())
	if cache.TTL() != time.Minute {
		t.Fatalf("TTL = %v", cache.TTL())
	}
}

package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/spendwise/spendwise/internal/ledger/domain"
	"github.com/spendwise/spendwise/internal/ledger/service"
)

func newService(t *testing.T, opts ...func(*service.Options)) (*service.Service, *fakeTransactionRepo, *fakeBudgetRepo, *fakeCache) {
	t.Helper()

	txRepo := newFakeTransactionRepo()
	budgetRepo := newFakeBudgetRepo()
	cache := newFakeCache()

	options := service.Options{
		Transactions: txRepo,
		Budgets:      budgetRepo,
		Cache:        cache,
		Clock:        &fakeClock{now: time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)},
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		CacheTTL:     5 * time.Minute,
		BulkWorkers:  4,
		BulkMaxItems: 500,
		CSVMaxBytes:  1 << 20,
	}
	for _, fn := range opts {
		fn(&options)
	}

	svc, err := service.New(options)
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}
	return svc, txRepo, budgetRepo, cache
}

func TestCreateBudgetDefaultsToCurrentMonth(t *testing.T) {
	t.Parallel()

	svc, _, _, cache := newService(t)
	budget, created, err := svc.CreateBudget(context.Background(), "user-1", service.BudgetInput{
		Category:   "Продукты",
		LimitMinor: 1_500_000,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !created {
		t.Fatal("the first upsert must report created=true")
	}
	if got := domain.FormatPeriod(budget.Period); got != "2026-03" {
		t.Fatalf("period = %q, want 2026-03 (the frozen clock)", got)
	}
	if budget.UserID != "user-1" {
		t.Fatalf("user id = %q", budget.UserID)
	}
	if cache.invalidates != 1 {
		t.Fatalf("cache invalidations = %d, want 1", cache.invalidates)
	}

	if _, created, err = svc.CreateBudget(context.Background(), "user-1", service.BudgetInput{
		Category:   "Продукты",
		LimitMinor: 2_000_000,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if created {
		t.Fatal("the second upsert must report created=false")
	}
}

func TestCreateBudgetValidation(t *testing.T) {
	t.Parallel()

	svc, _, _, _ := newService(t)

	cases := []struct {
		name  string
		input service.BudgetInput
	}{
		{name: "empty category", input: service.BudgetInput{Category: " ", LimitMinor: 1000}},
		{name: "zero limit", input: service.BudgetInput{Category: "Кафе", LimitMinor: 0}},
		{name: "negative limit", input: service.BudgetInput{Category: "Кафе", LimitMinor: -100}},
		{name: "bad period", input: service.BudgetInput{Category: "Кафе", Period: "2026-3", LimitMinor: 1000}},
		{name: "bad currency", input: service.BudgetInput{Category: "Кафе", Currency: "RUBLE", LimitMinor: 1000}},
	}
	for _, tc := range cases {
		_, _, err := svc.CreateBudget(context.Background(), "user-1", tc.input)
		if !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("%s: error = %v, want ErrValidation", tc.name, err)
		}
	}

	if _, _, err := svc.CreateBudget(context.Background(), "", service.BudgetInput{Category: "Кафе", LimitMinor: 1000}); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("missing user: error = %v, want ErrUnauthorized", err)
	}
}

func TestCreateTransactionAppliesBudgetRule(t *testing.T) {
	t.Parallel()

	svc, txRepo, budgetRepo, cache := newService(t)
	ctx := context.Background()

	if _, _, err := svc.CreateBudget(ctx, "user-1", service.BudgetInput{
		Category:   "Продукты",
		Period:     "2026-03",
		LimitMinor: 1_500_000,
	}); err != nil {
		t.Fatalf("create budget: %v", err)
	}
	txRepo.limits["Продукты"] = 1_500_000
	_ = budgetRepo

	// 1000.00 fits into the 15000.00 limit.
	_, status, err := svc.CreateTransaction(ctx, "user-1", service.TransactionInput{
		AmountMinor: 100_000,
		Category:    "Продукты",
		OccurredAt:  "2026-03-10",
	})
	if err != nil {
		t.Fatalf("first transaction: %v", err)
	}
	if !status.HasBudget || status.UsagePercent != 6.67 {
		t.Fatalf("status = %+v", status)
	}

	// The second one would overflow the limit and must be rejected without
	// creating a row.
	_, _, err = svc.CreateTransaction(ctx, "user-1", service.TransactionInput{
		AmountMinor: 1_450_000,
		Category:    "Продукты",
		OccurredAt:  "2026-03-11",
	})
	if !errors.Is(err, domain.ErrBudgetExceeded) {
		t.Fatalf("error = %v, want ErrBudgetExceeded", err)
	}
	var exceeded *domain.BudgetExceededError
	if !errors.As(err, &exceeded) {
		t.Fatalf("error type = %T", err)
	}
	if exceeded.Category != "Продукты" || exceeded.LimitMinor != 1_500_000 || exceeded.SpentMinor != 100_000 {
		t.Fatalf("details = %+v", exceeded)
	}
	if got := txRepo.count(); got != 1 {
		t.Fatalf("stored transactions = %d, want 1 (the rejected one must not be written)", got)
	}
	if cache.invalidates < 1 {
		t.Fatal("the report cache must be invalidated after a write")
	}
}

func TestIncomeIsNotLimitedByBudget(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	txRepo.limits["Зарплата"] = 100_000

	tx, status, err := svc.CreateTransaction(context.Background(), "user-1", service.TransactionInput{
		Kind:        "income",
		AmountMinor: 50_000_000,
		Category:    "Зарплата",
		OccurredAt:  "2026-03-05",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status.HasBudget {
		t.Fatalf("income must not report a budget status: %+v", status)
	}
	if tx.Kind != domain.KindIncome {
		t.Fatalf("kind = %q", tx.Kind)
	}
}

func TestCreateTransactionDefaults(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)

	tx, _, err := svc.CreateTransaction(context.Background(), "user-1", service.TransactionInput{
		AmountMinor: 5000,
		Category:    " Кафе ",
		Source:      "sheets",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if domain.FormatDate(tx.OccurredAt) != "2026-03-15" {
		t.Fatalf("occurred_at = %s, want the clock date", domain.FormatDate(tx.OccurredAt))
	}
	if tx.Category != "Кафе" {
		t.Fatalf("category = %q", tx.Category)
	}
	if tx.Source != domain.SourceSheets {
		t.Fatalf("source = %q", tx.Source)
	}
	if tx.Currency != domain.DefaultCurrency {
		t.Fatalf("currency = %q", tx.Currency)
	}
	if txRepo.count() != 1 {
		t.Fatalf("stored = %d", txRepo.count())
	}
}

func TestListTransactions(t *testing.T) {
	t.Parallel()

	svc, _, _, _ := newService(t)
	ctx := context.Background()

	for i, day := range []string{"2026-03-01", "2026-03-02", "2026-03-03"} {
		if _, _, err := svc.CreateTransaction(ctx, "user-1", service.TransactionInput{
			AmountMinor: int64(1000 * (i + 1)),
			Category:    "Кафе",
			OccurredAt:  day,
		}); err != nil {
			t.Fatalf("create: %v", err)
		}
	}

	items, total, err := svc.ListTransactions(ctx, "user-1", domain.TransactionFilter{Limit: 2})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want the page size 2", len(items))
	}

	if _, _, err := svc.ListTransactions(ctx, "user-1", domain.TransactionFilter{Limit: 10_000}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("error = %v, want ErrValidation", err)
	}
}

func TestSummaryUsesCache(t *testing.T) {
	t.Parallel()

	svc, txRepo, budgetRepo, cache := newService(t)
	ctx := context.Background()

	if _, _, err := svc.CreateTransaction(ctx, "user-1", service.TransactionInput{
		AmountMinor: 420_000, Category: "Продукты", OccurredAt: "2026-03-05",
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := svc.CreateTransaction(ctx, "user-1", service.TransactionInput{
		AmountMinor: 25_000, Category: "Кафе", OccurredAt: "2026-03-06",
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := svc.CreateTransaction(ctx, "user-1", service.TransactionInput{
		Kind: "income", AmountMinor: 200_000, Category: "Зарплата", OccurredAt: "2026-03-07",
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	txRepo.limits["Продукты"] = 500_000
	if _, _, err := budgetRepo.Upsert(ctx, domain.Budget{
		UserID: "user-1", Category: "Продукты", Period: domain.MustParseDate("2026-03-01"), LimitMinor: 500_000, Currency: "RUB",
	}); err != nil {
		t.Fatalf("budget: %v", err)
	}

	summary, cached, err := svc.Summary(ctx, "user-1", "2026-03-01", "2026-03-31", false)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if cached {
		t.Fatal("the first call must be a cache miss")
	}
	if summary.TotalSpentMinor != 445_000 || summary.TotalIncomeMinor != 200_000 {
		t.Fatalf("summary totals = %d/%d", summary.TotalSpentMinor, summary.TotalIncomeMinor)
	}
	if summary.NetMinor != -245_000 {
		t.Fatalf("net = %d", summary.NetMinor)
	}
	if summary.BudgetLimitMinor != 500_000 || summary.Categories[0].Category != "Продукты" {
		t.Fatalf("summary = %+v", summary)
	}

	summaryAgain, cached, err := svc.Summary(ctx, "user-1", "2026-03-01", "2026-03-31", false)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if !cached {
		t.Fatal("the second call must be served from the cache")
	}
	if summaryAgain.TotalSpentMinor != summary.TotalSpentMinor {
		t.Fatal("cached summary differs from the computed one")
	}
	if cache.hits != 1 || cache.misses != 1 {
		t.Fatalf("hits/misses = %d/%d", cache.hits, cache.misses)
	}

	// A write invalidates the cache, so the next report is fresh again.
	if _, _, err := svc.CreateTransaction(ctx, "user-1", service.TransactionInput{
		AmountMinor: 1000, Category: "Кафе", OccurredAt: "2026-03-08",
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	afterWrite, cached, err := svc.Summary(ctx, "user-1", "2026-03-01", "2026-03-31", false)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if cached {
		t.Fatal("the cache must be invalidated by a write")
	}
	if afterWrite.TotalSpentMinor != 446_000 {
		t.Fatalf("total after write = %d", afterWrite.TotalSpentMinor)
	}

	// refresh=true bypasses the cache even when it is warm.
	if _, _, err := svc.Summary(ctx, "user-1", "2026-03-01", "2026-03-31", true); err != nil {
		t.Fatalf("summary: %v", err)
	}
}

func TestSummaryFallsBackWhenCacheFails(t *testing.T) {
	t.Parallel()

	svc, _, _, cache := newService(t)
	cache.failGet = true

	summary, cached, err := svc.Summary(context.Background(), "user-1", "2026-03-01", "2026-03-31", false)
	if err != nil {
		t.Fatalf("a broken cache must not fail the request: %v", err)
	}
	if cached {
		t.Fatal("cached must be false")
	}
	if summary.From.IsZero() {
		t.Fatal("the summary must be computed")
	}
}

func TestSummaryValidation(t *testing.T) {
	t.Parallel()

	svc, _, _, _ := newService(t)

	cases := []struct{ from, to string }{
		{"2026-03-01", "2026-02-01"},
		{"", "2026-03-01"},
		{"2026-03-01", "не дата"},
	}
	for _, tc := range cases {
		if _, _, err := svc.Summary(context.Background(), "user-1", tc.from, tc.to, false); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("range %s..%s: error = %v, want ErrValidation", tc.from, tc.to, err)
		}
	}
}

func TestDeleteBudget(t *testing.T) {
	t.Parallel()

	svc, _, budgetRepo, cache := newService(t)
	ctx := context.Background()

	if _, _, err := svc.CreateBudget(ctx, "user-1", service.BudgetInput{Category: "Кафе", Period: "2026-03", LimitMinor: 5000}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.DeleteBudget(ctx, "user-1", "Кафе", "2026-03"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if budgetRepo.deletes != 1 {
		t.Fatalf("deletes = %d", budgetRepo.deletes)
	}
	if cache.invalidates < 2 {
		t.Fatalf("invalidations = %d, want at least 2", cache.invalidates)
	}
	if err := svc.DeleteBudget(ctx, "user-1", "Кафе", "2026-03"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

func TestListBudgets(t *testing.T) {
	t.Parallel()

	svc, _, _, _ := newService(t)
	ctx := context.Background()

	for _, category := range []string{"Продукты", "Кафе"} {
		if _, _, err := svc.CreateBudget(ctx, "user-1", service.BudgetInput{Category: category, LimitMinor: 10_000}); err != nil {
			t.Fatalf("create: %v", err)
		}
	}

	items, err := svc.ListBudgets(ctx, "user-1", "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}

	if _, err := svc.ListBudgets(ctx, "user-1", "03-2026"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("error = %v, want ErrValidation", err)
	}
}

func TestServiceOptionsValidation(t *testing.T) {
	t.Parallel()

	if _, err := service.New(service.Options{}); err == nil {
		t.Fatal("an empty options struct must be rejected")
	}
	if _, err := service.New(service.Options{
		Transactions: newFakeTransactionRepo(),
		Budgets:      newFakeBudgetRepo(),
	}); err == nil {
		t.Fatal("a missing clock must be rejected")
	}
}

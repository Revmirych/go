package domain_test

import (
	"testing"
	"time"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

func TestBuildSummary(t *testing.T) {
	t.Parallel()

	from := domain.MustParseDate("2026-03-01")
	to := domain.MustParseDate("2026-03-31")
	generated := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)

	budgets := []domain.Budget{
		{Category: "Продукты", LimitMinor: 50_000, Period: from},
		{Category: "Кафе", LimitMinor: 20_000, Period: from},
		{Category: "Транспорт", LimitMinor: 5_000, Period: from},
	}
	spending := []domain.SpendingByCategory{
		{Category: "Продукты", Spent: 42_000, Count: 4},
		{Category: "Кафе", Spent: 25_000, Count: 3},
		{Category: "Книги", Spent: 3_000, Count: 1},
	}
	totals := domain.Totals{SpentMinor: 70_000, IncomeMinor: 200_000, Count: 9}

	got := domain.BuildSummary(from, to, spending, budgets, totals, generated)

	if got.TotalSpentMinor != 70_000 || got.TotalIncomeMinor != 200_000 {
		t.Fatalf("totals = %d/%d", got.TotalSpentMinor, got.TotalIncomeMinor)
	}
	if got.NetMinor != 130_000 {
		t.Fatalf("net = %d", got.NetMinor)
	}
	if got.TransactionsCount != 9 {
		t.Fatalf("count = %d", got.TransactionsCount)
	}
	if len(got.Categories) != 4 {
		t.Fatalf("categories = %d, want 4 (spending + budget-only)", len(got.Categories))
	}
	// Sorted by spending desc: Продукты (42000), Кафе (25000), Книги (3000),
	// Транспорт (0, budget only).
	wantOrder := []string{"Продукты", "Кафе", "Книги", "Транспорт"}
	for i, want := range wantOrder {
		if got.Categories[i].Category != want {
			t.Fatalf("category[%d] = %q, want %q", i, got.Categories[i].Category, want)
		}
	}

	food := got.Categories[0]
	if food.LimitMinor != 50_000 || food.RemainingMinor != 8_000 {
		t.Fatalf("food limits = %+v", food)
	}
	if food.UsagePercent != 84 {
		t.Fatalf("food usage = %v", food.UsagePercent)
	}
	if food.Exceeded {
		t.Fatal("food must not be exceeded")
	}

	cafe := got.Categories[1]
	if !cafe.Exceeded || cafe.RemainingMinor != -5_000 || cafe.UsagePercent != 125 {
		t.Fatalf("cafe = %+v", cafe)
	}

	books := got.Categories[2]
	if books.LimitMinor != 0 || books.Exceeded || books.RemainingMinor != 0 {
		t.Fatalf("books without budget = %+v", books)
	}

	if got.BudgetLimitMinor != 75_000 {
		t.Fatalf("budget limit = %d, want 75000", got.BudgetLimitMinor)
	}
	// Only categories that have a budget count towards the budget section.
	if got.BudgetSpentMinor != 67_000 {
		t.Fatalf("budget spent = %d, want 67000", got.BudgetSpentMinor)
	}
	if got.BudgetUsage != 89.33 {
		t.Fatalf("budget usage = %v, want 89.33", got.BudgetUsage)
	}
	if !got.GeneratedAt.Equal(generated) {
		t.Fatalf("generated_at = %s", got.GeneratedAt)
	}
	if !got.From.Equal(from) || !got.To.Equal(to) {
		t.Fatalf("range = %s..%s", domain.FormatDate(got.From), domain.FormatDate(got.To))
	}
}

func TestBuildSummaryEmpty(t *testing.T) {
	t.Parallel()

	from := domain.MustParseDate("2026-04-01")
	to := domain.MustParseDate("2026-04-30")
	got := domain.BuildSummary(from, to, nil, nil, domain.Totals{}, from)

	if len(got.Categories) != 0 {
		t.Fatalf("categories = %d, want 0", len(got.Categories))
	}
	if got.TotalSpentMinor != 0 || got.BudgetLimitMinor != 0 || got.BudgetUsage != 0 {
		t.Fatalf("summary must be zeroed: %+v", got)
	}
	if got.Categories == nil {
		t.Fatal("categories must be an empty slice, not nil (JSON must render [])")
	}
	if got.Currency != domain.DefaultCurrency {
		t.Fatalf("currency = %q", got.Currency)
	}
}

func TestBuildSummaryMultiMonthBudgets(t *testing.T) {
	t.Parallel()

	from := domain.MustParseDate("2026-01-01")
	to := domain.MustParseDate("2026-03-31")

	budgets := []domain.Budget{
		{Category: "Продукты", LimitMinor: 30_000, Period: domain.MustParseDate("2026-01-01")},
		{Category: "Продукты", LimitMinor: 30_000, Period: domain.MustParseDate("2026-02-01")},
		{Category: "Продукты", LimitMinor: 30_000, Period: domain.MustParseDate("2026-03-01")},
	}
	spending := []domain.SpendingByCategory{{Category: "Продукты", Spent: 80_000, Count: 10}}

	got := domain.BuildSummary(from, to, spending, budgets, domain.Totals{SpentMinor: 80_000}, from)
	if got.BudgetLimitMinor != 90_000 {
		t.Fatalf("limit = %d, want 90000 (3 months summed)", got.BudgetLimitMinor)
	}
	if got.Categories[0].Exceeded {
		t.Fatal("quarterly limit of 90000 must not be exceeded by 80000")
	}
}

func TestNewBudgetStatus(t *testing.T) {
	t.Parallel()

	if s := domain.NewBudgetStatus(0, 0, 100); s.HasBudget {
		t.Fatal("status without budget must have HasBudget=false")
	}

	s := domain.NewBudgetStatus(10_000, 9_000, 500)
	if !s.HasBudget || s.SpentMinor != 9_500 || s.Exceeded {
		t.Fatalf("status = %+v", s)
	}
	if s.UsagePercent != 95 {
		t.Fatalf("usage = %v", s.UsagePercent)
	}

	over := domain.NewBudgetStatus(10_000, 9_900, 500)
	if !over.Exceeded || over.UsagePercent != 104 {
		t.Fatalf("over = %+v", over)
	}
}

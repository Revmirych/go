package domain_test

import (
	"errors"
	"testing"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

func TestEnsureWithinBudget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		amount      int64
		limit       int64
		spent       int64
		wantErr     bool
		wantDetails bool
	}{
		{name: "no budget configured", amount: 10_000, limit: 0, spent: 50_000},
		{name: "negative limit means no budget", amount: 10_000, limit: -1, spent: 0},
		{name: "well below the limit", amount: 10_000, limit: 100_000, spent: 5_000},
		{name: "exactly reaches the limit", amount: 10_000, limit: 100_000, spent: 90_000},
		{name: "one kopeck above the limit", amount: 10_001, limit: 100_000, spent: 90_000, wantErr: true, wantDetails: true},
		{name: "budget already exceeded", amount: 100, limit: 100_000, spent: 150_000, wantErr: true, wantDetails: true},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := domain.EnsureWithinBudget(tt.amount, tt.limit, tt.spent)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("EnsureWithinBudget(%d, %d, %d) = nil, want error", tt.amount, tt.limit, tt.spent)
				}
				if !errors.Is(err, domain.ErrBudgetExceeded) {
					t.Fatalf("error = %v, want ErrBudgetExceeded", err)
				}
				if tt.wantDetails {
					var be *domain.BudgetExceededError
					if !errors.As(err, &be) {
						t.Fatalf("error = %T, want *domain.BudgetExceededError", err)
					}
					if be.LimitMinor != tt.limit || be.SpentMinor != tt.spent || be.AmountMinor != tt.amount {
						t.Fatalf("details = %+v, want limit=%d spent=%d amount=%d", be, tt.limit, tt.spent, tt.amount)
					}
					if len(be.Details()) == 0 {
						t.Fatal("Details() must not be empty")
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("EnsureWithinBudget(%d, %d, %d) unexpected error: %v", tt.amount, tt.limit, tt.spent, err)
			}
		})
	}
}

func TestEnsureWithinBudgetForSetsCategory(t *testing.T) {
	t.Parallel()

	err := domain.EnsureWithinBudgetFor("Продукты", 500, 1000, 900)
	var be *domain.BudgetExceededError
	if !errors.As(err, &be) {
		t.Fatalf("error = %v, want *BudgetExceededError", err)
	}
	if be.Category != "Продукты" {
		t.Fatalf("category = %q", be.Category)
	}
	if be.Details()["category"] != "Продукты" {
		t.Fatalf("details category = %q", be.Details()["category"])
	}
}

func TestNewBudget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		params    domain.NewBudgetParams
		wantErr   bool
		wantField string
	}{
		{
			name: "valid",
			params: domain.NewBudgetParams{
				Category:   " Продукты ",
				Period:     domain.MustParseDate("2026-03-18"),
				LimitMinor: 50_000,
			},
		},
		{
			name: "zero limit",
			params: domain.NewBudgetParams{
				Category: "Продукты",
				Period:   domain.MustParseDate("2026-03-18"),
			},
			wantErr:   true,
			wantField: "limit",
		},
		{
			name: "missing category",
			params: domain.NewBudgetParams{
				Period:     domain.MustParseDate("2026-03-18"),
				LimitMinor: 1000,
			},
			wantErr:   true,
			wantField: "category",
		},
		{
			name: "missing period",
			params: domain.NewBudgetParams{
				Category:   "Продукты",
				LimitMinor: 1000,
			},
			wantErr:   true,
			wantField: "period",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := domain.NewBudget(tt.params)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				var ve *domain.ValidationError
				if !errors.As(err, &ve) || ve.Field != tt.wantField {
					t.Fatalf("error = %v, want field %q", err, tt.wantField)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Category != "Продукты" {
				t.Fatalf("category = %q", got.Category)
			}
			if domain.FormatPeriod(got.Period) != "2026-03" {
				t.Fatalf("period = %s", domain.FormatPeriod(got.Period))
			}
		})
	}
}

func TestBudgetCalculations(t *testing.T) {
	t.Parallel()

	b := domain.Budget{LimitMinor: 10_000, SpentMinor: 12_500}
	if !b.Exceeded() {
		t.Fatal("budget must be reported as exceeded")
	}
	if got := b.Remaining(); got != -2_500 {
		t.Fatalf("Remaining() = %d, want -2500", got)
	}
	if got := b.UsagePercent(); got != 125 {
		t.Fatalf("UsagePercent() = %v, want 125", got)
	}

	empty := domain.Budget{}
	if empty.Exceeded() {
		t.Fatal("budget without limit must not be exceeded")
	}
}

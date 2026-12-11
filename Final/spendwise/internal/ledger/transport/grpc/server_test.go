package grpcserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
	"github.com/spendwise/spendwise/internal/ledger/domain"
	"github.com/spendwise/spendwise/internal/platform/grpcerr"
)

func TestCurrentUserRequiresAuthentication(t *testing.T) {
	t.Parallel()

	server := New(nil, "test")
	_, err := server.DeleteBudget(context.Background(), &ledgerv1.DeleteBudgetRequest{Category: "Кафе"})
	if grpcerr.Parse(err).Code != codes.Unauthenticated {
		t.Fatalf("code = %v, want Unauthenticated", grpcerr.Parse(err).Code)
	}
}

func TestToStatusMapping(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		err    error
		code   codes.Code
		reason string
	}{
		{
			name:   "validation",
			err:    domain.Validationf("amount", "must be positive"),
			code:   codes.InvalidArgument,
			reason: domain.CodeValidation,
		},
		{
			name:   "not found",
			err:    domain.ErrNotFound,
			code:   codes.NotFound,
			reason: domain.CodeNotFound,
		},
		{
			name:   "already exists",
			err:    domain.ErrAlreadyExists,
			code:   codes.AlreadyExists,
			reason: domain.CodeAlreadyExists,
		},
		{
			name:   "unauthorized",
			err:    domain.ErrUnauthorized,
			code:   codes.Unauthenticated,
			reason: "unauthorized",
		},
		{
			name:   "budget exceeded",
			err:    &domain.BudgetExceededError{Category: "Продукты", LimitMinor: 100, SpentMinor: 90, AmountMinor: 20},
			code:   codes.FailedPrecondition,
			reason: domain.CodeBudgetExceeded,
		},
		{
			name:   "internal",
			err:    domain.ErrInternal,
			code:   codes.Internal,
			reason: domain.CodeInternal,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			detail := grpcerr.Parse(toStatus(tc.err))
			if detail.Code != tc.code {
				t.Fatalf("code = %s, want %s", detail.Code, tc.code)
			}
			if detail.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", detail.Reason, tc.reason)
			}
		})
	}
}

func TestToStatusKeepsBudgetDetails(t *testing.T) {
	t.Parallel()

	detail := grpcerr.Parse(toStatus(&domain.BudgetExceededError{
		Category: "Продукты", LimitMinor: 1_500_000, SpentMinor: 1_000_000, AmountMinor: 700_000,
	}))
	if detail.Metadata["category"] != "Продукты" {
		t.Fatalf("metadata = %v", detail.Metadata)
	}
	if detail.Metadata["limit_minor"] != "1500000" {
		t.Fatalf("metadata = %v", detail.Metadata)
	}
	if detail.Message == "" {
		t.Fatal("a rejection must carry a human readable message")
	}
}

func TestToStatusCanceledContext(t *testing.T) {
	t.Parallel()

	if got := grpcerr.Parse(toStatus(context.Canceled)).Code; got != codes.Canceled {
		t.Fatalf("code = %s, want Canceled", got)
	}
	if got := grpcerr.Parse(toStatus(context.DeadlineExceeded)).Code; got != codes.DeadlineExceeded {
		t.Fatalf("code = %s, want DeadlineExceeded", got)
	}
	if err := toStatus(nil); err != nil {
		t.Fatalf("nil must map to nil, got %v", err)
	}
}

func TestToStatusUnknownError(t *testing.T) {
	t.Parallel()

	if got := grpcerr.Parse(toStatus(errors.New("unexpected"))).Code; got != codes.Internal {
		t.Fatalf("code = %s, want Internal", got)
	}
}

func TestConverters(t *testing.T) {
	t.Parallel()

	period := domain.MustParseDate("2026-03-01")
	budget := budgetToProto(domain.Budget{
		ID: "b-1", Category: "Продукты", Period: period, LimitMinor: 1_500_000,
		Currency: "RUB", SpentMinor: 1_000_000,
	})
	if budget.GetPeriod() != "2026-03" || budget.GetUsagePercent() != 66.67 {
		t.Fatalf("budget = %+v", budget)
	}

	tx := transactionToProto(domain.Transaction{
		ID: "t-1", Kind: domain.KindExpense, AmountMinor: 150_050, Currency: "RUB",
		Category: "Продукты", OccurredAt: domain.MustParseDate("2026-03-15"), Source: domain.SourceAPI,
	})
	if tx.GetOccurredAt() != "2026-03-15" || tx.GetAmountMinor() != 150_050 || tx.GetKind() != "expense" {
		t.Fatalf("transaction = %+v", tx)
	}

	status := budgetStatusToProto(domain.BudgetStatus{HasBudget: true, LimitMinor: 100, SpentMinor: 50, UsagePercent: 50})
	if !status.GetHasBudget() || status.GetUsagePercent() != 50 {
		t.Fatalf("status = %+v", status)
	}

	summary := summaryToProto(domain.Summary{
		From: domain.MustParseDate("2026-03-01"), To: domain.MustParseDate("2026-03-31"),
		Currency: "RUB", TotalSpentMinor: 70_000, TransactionsCount: 4,
		Categories: []domain.CategoryReport{{Category: "Продукты", SpentMinor: 42_000, LimitMinor: 50_000}},
	})
	if summary.GetFromDate() != "2026-03-01" || summary.GetTransactionsCount() != 4 {
		t.Fatalf("summary = %+v", summary)
	}
	if len(summary.GetCategories()) != 1 || summary.GetCategories()[0].GetCategory() != "Продукты" {
		t.Fatalf("categories = %+v", summary.GetCategories())
	}
	if timestamp(period) == nil || timestamp(period).AsTime().IsZero() {
		t.Fatal("timestamp must convert a real time")
	}
	if timestamp(zeroTime()) != nil {
		t.Fatal("a zero time must produce a nil timestamp")
	}
}

func zeroTime() (t time.Time) { return }

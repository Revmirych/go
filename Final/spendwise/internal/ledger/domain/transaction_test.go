package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

func TestNewTransaction(t *testing.T) {
	t.Parallel()

	date := domain.MustParseDate("2026-03-15")

	tests := []struct {
		name       string
		params     domain.NewTransactionParams
		wantField  string
		wantErr    bool
		wantKind   domain.Kind
		wantSource domain.Source
		wantCurr   string
	}{
		{
			name: "expense with defaults",
			params: domain.NewTransactionParams{
				AmountMinor: 150000,
				Category:    "Продукты",
				OccurredAt:  date,
			},
			wantKind:   domain.KindExpense,
			wantSource: domain.SourceAPI,
			wantCurr:   "RUB",
		},
		{
			name: "income from sheets",
			params: domain.NewTransactionParams{
				Kind:        "income",
				AmountMinor: 500000,
				Category:    "Зарплата",
				Currency:    "usd",
				OccurredAt:  date,
				Source:      "sheets",
			},
			wantKind:   domain.KindIncome,
			wantSource: domain.SourceSheets,
			wantCurr:   "USD",
		},
		{
			name: "zero amount",
			params: domain.NewTransactionParams{
				AmountMinor: 0,
				Category:    "Кафе",
				OccurredAt:  date,
			},
			wantErr:   true,
			wantField: "amount",
		},
		{
			name: "negative amount",
			params: domain.NewTransactionParams{
				AmountMinor: -100,
				Category:    "Кафе",
				OccurredAt:  date,
			},
			wantErr:   true,
			wantField: "amount",
		},
		{
			name: "amount above maximum",
			params: domain.NewTransactionParams{
				AmountMinor: domain.MaxAmountMinor + 1,
				Category:    "Кафе",
				OccurredAt:  date,
			},
			wantErr:   true,
			wantField: "amount",
		},
		{
			name: "empty category",
			params: domain.NewTransactionParams{
				AmountMinor: 1000,
				Category:    "   ",
				OccurredAt:  date,
			},
			wantErr:   true,
			wantField: "category",
		},
		{
			name: "unknown kind",
			params: domain.NewTransactionParams{
				Kind:        "transfer",
				AmountMinor: 1000,
				Category:    "Кафе",
				OccurredAt:  date,
			},
			wantErr:   true,
			wantField: "kind",
		},
		{
			name: "bad currency",
			params: domain.NewTransactionParams{
				AmountMinor: 1000,
				Category:    "Кафе",
				Currency:    "RUBLE",
				OccurredAt:  date,
			},
			wantErr:   true,
			wantField: "currency",
		},
		{
			name: "missing date",
			params: domain.NewTransactionParams{
				AmountMinor: 1000,
				Category:    "Кафе",
			},
			wantErr:   true,
			wantField: "occurred_at",
		},
		{
			name: "date out of range",
			params: domain.NewTransactionParams{
				AmountMinor: 1000,
				Category:    "Кафе",
				OccurredAt:  time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC),
			},
			wantErr:   true,
			wantField: "occurred_at",
		},
		{
			name: "description too long",
			params: domain.NewTransactionParams{
				AmountMinor: 1000,
				Category:    "Кафе",
				Description: string(make([]rune, 256)),
				OccurredAt:  date,
			},
			wantErr:   true,
			wantField: "description",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := domain.NewTransaction(tt.params)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("NewTransaction() = %+v, want error", got)
				}
				if !errors.Is(err, domain.ErrValidation) {
					t.Fatalf("NewTransaction() error = %v, want ErrValidation", err)
				}
				var ve *domain.ValidationError
				if errors.As(err, &ve) && ve.Field != tt.wantField {
					t.Fatalf("NewTransaction() invalid field = %q, want %q", ve.Field, tt.wantField)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewTransaction() unexpected error: %v", err)
			}
			if got.Kind != tt.wantKind {
				t.Fatalf("kind = %q, want %q", got.Kind, tt.wantKind)
			}
			if got.Source != tt.wantSource {
				t.Fatalf("source = %q, want %q", got.Source, tt.wantSource)
			}
			if got.Currency != tt.wantCurr {
				t.Fatalf("currency = %q, want %q", got.Currency, tt.wantCurr)
			}
			if !got.OccurredAt.Equal(date) {
				t.Fatalf("occurred_at = %s, want %s", got.OccurredAt, date)
			}
		})
	}
}

func TestTransactionTruncatesTime(t *testing.T) {
	t.Parallel()

	got, err := domain.NewTransaction(domain.NewTransactionParams{
		AmountMinor: 1000,
		Category:    "Кафе",
		OccurredAt:  time.Date(2026, 3, 15, 18, 42, 11, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if domain.FormatDate(got.OccurredAt) != "2026-03-15" {
		t.Fatalf("occurred_at = %s", got.OccurredAt)
	}
	if got.OccurredAt.Hour() != 0 || got.OccurredAt.Minute() != 0 {
		t.Fatalf("occurred_at must be truncated to midnight, got %s", got.OccurredAt)
	}
	if !got.Period().Equal(domain.MustParseDate("2026-03-01")) {
		t.Fatalf("period = %s", domain.FormatPeriod(got.Period()))
	}
}

func TestParseKindAndSource(t *testing.T) {
	t.Parallel()

	if k, err := domain.ParseKind(" EXPENSE "); err != nil || k != domain.KindExpense {
		t.Fatalf("ParseKind(EXPENSE) = %q, %v", k, err)
	}
	if _, err := domain.ParseKind("transfer"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("ParseKind(transfer) error = %v", err)
	}
	if s, err := domain.ParseSource("google_sheets"); err != nil || s != domain.SourceSheets {
		t.Fatalf("ParseSource(google_sheets) = %q, %v", s, err)
	}
	if _, err := domain.ParseSource("telegram"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("ParseSource(telegram) error = %v", err)
	}
}

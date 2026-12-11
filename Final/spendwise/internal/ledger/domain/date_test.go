package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

func TestParseDate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "valid", input: "2026-03-15", want: "2026-03-15"},
		{name: "leap day", input: "2028-02-29", want: "2028-02-29"},
		{name: "rfc3339 rejected", input: "2026-03-15T10:00:00Z", wantErr: true},
		{name: "day first", input: "15.03.2026", wantErr: true},
		{name: "empty", input: "", wantErr: true},
		{name: "too early", input: "1999-12-31", wantErr: true},
		{name: "impossible date", input: "2026-02-30", wantErr: true},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := domain.ParseDate(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseDate(%q) = %s, want error", tt.input, got)
				}
				if !errors.Is(err, domain.ErrValidation) {
					t.Fatalf("error = %v, want ErrValidation", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if domain.FormatDate(got) != tt.want {
				t.Fatalf("ParseDate(%q) = %s, want %s", tt.input, domain.FormatDate(got), tt.want)
			}
			if got.Location() != time.UTC {
				t.Fatalf("date must be in UTC, got %s", got.Location())
			}
		})
	}
}

func TestParsePeriod(t *testing.T) {
	t.Parallel()

	got, err := domain.ParsePeriod("2026-11")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Day() != 1 || got.Month() != time.November || got.Year() != 2026 {
		t.Fatalf("ParsePeriod(2026-11) = %s", got)
	}

	for _, raw := range []string{"2026-13", "2026-11-01", "november", ""} {
		if _, err := domain.ParsePeriod(raw); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("ParsePeriod(%q) error = %v, want ErrValidation", raw, err)
		}
	}
}

func TestMonthHelpers(t *testing.T) {
	t.Parallel()

	d := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	if got := domain.MonthStart(d); !got.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("MonthStart = %s", got)
	}
	if got := domain.MonthEnd(d); !got.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("MonthEnd = %s", got)
	}
	if got := domain.FormatPeriod(d); got != "2026-12" {
		t.Fatalf("FormatPeriod = %q", got)
	}
}

func TestValidateRange(t *testing.T) {
	t.Parallel()

	from := domain.MustParseDate("2026-03-01")
	to := domain.MustParseDate("2026-03-31")

	if err := domain.ValidateRange(from, to); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := domain.ValidateRange(to, from); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("reversed range error = %v", err)
	}
	if err := domain.ValidateRange(from, from.AddDate(6, 0, 0)); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("too long range error = %v", err)
	}
	if err := domain.ValidateRange(time.Time{}, to); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("zero from error = %v", err)
	}
	if got := domain.DaysInclusive(from, to); got != 31 {
		t.Fatalf("DaysInclusive = %d, want 31", got)
	}
}

func TestNormalizePage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		limit      int
		offset     int
		wantLimit  int
		wantOffset int
		wantErr    bool
	}{
		{name: "defaults", limit: 0, offset: 0, wantLimit: domain.DefaultPageSize},
		{name: "explicit", limit: 10, offset: 20, wantLimit: 10, wantOffset: 20},
		{name: "max", limit: domain.MaxPageSize, wantLimit: domain.MaxPageSize},
		{name: "above max", limit: domain.MaxPageSize + 1, wantErr: true},
		{name: "negative offset", offset: -1, wantErr: true},
		{name: "negative limit", limit: -5, wantErr: true},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			limit, offset, err := domain.NormalizePage(tt.limit, tt.offset)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if limit != tt.wantLimit || offset != tt.wantOffset {
				t.Fatalf("got (%d, %d), want (%d, %d)", limit, offset, tt.wantLimit, tt.wantOffset)
			}
		})
	}
}

func TestTransactionFilterValidate(t *testing.T) {
	t.Parallel()

	f := domain.TransactionFilter{
		From:  domain.MustParseDate("2026-03-01"),
		To:    domain.MustParseDate("2026-03-31"),
		Kind:  domain.KindExpense,
		Limit: 25,
	}
	if err := f.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if f.Limit != 25 {
		t.Fatalf("limit = %d", f.Limit)
	}

	bad := domain.TransactionFilter{Kind: "transfer"}
	if err := bad.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("error = %v", err)
	}
}

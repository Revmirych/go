package domain_test

import (
	"errors"
	"testing"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

func TestParseAmountMajor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    int64
		wantErr bool
	}{
		{name: "integer", input: "1250", want: 125000},
		{name: "one fraction digit", input: "10.5", want: 1050},
		{name: "two fraction digits", input: "1250.75", want: 125075},
		{name: "zero fraction", input: "0.00", want: 0},
		{name: "leading dot", input: ".99", want: 99},
		{name: "padded spaces", input: "  42.00  ", want: 4200},
		{name: "plus sign", input: "+7.10", want: 710},
		{name: "negative", input: "-15.25", want: -1525},
		{name: "max", input: "1000000000.00", want: domain.MaxAmountMinor},
		{name: "empty", input: "", wantErr: true},
		{name: "spaces only", input: "   ", wantErr: true},
		{name: "three fraction digits", input: "1.234", wantErr: true},
		{name: "trailing dot", input: "12.", wantErr: true},
		{name: "comma separator", input: "1,25", wantErr: true},
		{name: "exponent", input: "1e5", wantErr: true},
		{name: "letters", input: "12a", wantErr: true},
		{name: "sign only", input: "-", wantErr: true},
		{name: "too large", input: "1000000000.01", wantErr: true},
		{name: "thousand separators", input: "1 000.00", wantErr: true},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := domain.ParseAmountMajor(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseAmountMajor(%q) = %d, want error", tt.input, got)
				}
				if !errors.Is(err, domain.ErrInvalidAmount) {
					t.Fatalf("ParseAmountMajor(%q) error = %v, want ErrInvalidAmount", tt.input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseAmountMajor(%q) unexpected error: %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("ParseAmountMajor(%q) = %d, want %d", tt.input, got, tt.want)
			}
		})
	}
}

func TestFormatAmountMajor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		minor int64
		want  string
	}{
		{minor: 0, want: "0.00"},
		{minor: 5, want: "0.05"},
		{minor: 50, want: "0.50"},
		{minor: 125075, want: "1250.75"},
		{minor: -1525, want: "-15.25"},
		{minor: domain.MaxAmountMinor, want: "1000000000.00"},
	}
	for _, tt := range tests {
		if got := domain.FormatAmountMajor(tt.minor); got != tt.want {
			t.Fatalf("FormatAmountMajor(%d) = %q, want %q", tt.minor, got, tt.want)
		}
	}
}

func TestUsagePercent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		spent int64
		limit int64
		want  float64
	}{
		{name: "no limit", spent: 100, limit: 0, want: 0},
		{name: "half", spent: 5000, limit: 10000, want: 50},
		{name: "over", spent: 15000, limit: 10000, want: 150},
		{name: "fraction", spent: 1, limit: 3, want: 33.33},
		{name: "third of a rouble", spent: 3333, limit: 10000, want: 33.33},
	}
	for _, tt := range tests {
		if got := domain.UsagePercent(tt.spent, tt.limit); got != tt.want {
			t.Fatalf("%s: UsagePercent(%d, %d) = %v, want %v", tt.name, tt.spent, tt.limit, got, tt.want)
		}
	}
}

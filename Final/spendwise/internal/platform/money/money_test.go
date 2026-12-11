package money_test

import (
	"errors"
	"testing"

	"github.com/spendwise/spendwise/internal/platform/money"
)

func TestParseAmountMajor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input   string
		want    int64
		wantErr bool
	}{
		{input: "0", want: 0},
		{input: "1", want: 100},
		{input: "1.5", want: 150},
		{input: "1.05", want: 105},
		{input: "  42.00 ", want: 4200},
		{input: "-3.10", want: -310},
		{input: "+2", want: 200},
		{input: ".5", want: 50},
		{input: "1000000000.00", want: money.MaxAmountMinor},
		{input: "1000000000.01", wantErr: true},
		{input: "1.234", wantErr: true},
		{input: "", wantErr: true},
		{input: "-", wantErr: true},
		{input: "1,5", wantErr: true},
		{input: "1e3", wantErr: true},
	}
	for _, tt := range tests {
		got, err := money.ParseAmountMajor(tt.input)
		if tt.wantErr {
			if !errors.Is(err, money.ErrInvalidAmount) {
				t.Fatalf("%q: error = %v, want ErrInvalidAmount", tt.input, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: unexpected error: %v", tt.input, err)
		}
		if got != tt.want {
			t.Fatalf("%q: got %d, want %d", tt.input, got, tt.want)
		}
	}
}

func TestFormatAmountMajor(t *testing.T) {
	t.Parallel()

	cases := map[int64]string{
		0:                    "0.00",
		1:                    "0.01",
		10:                   "0.10",
		100:                  "1.00",
		125075:               "1250.75",
		-310:                 "-3.10",
		money.MaxAmountMinor: "1000000000.00",
	}
	for minor, want := range cases {
		if got := money.FormatAmountMajor(minor); got != want {
			t.Fatalf("FormatAmountMajor(%d) = %q, want %q", minor, got, want)
		}
	}
}

func TestValidAmount(t *testing.T) {
	t.Parallel()

	if money.ValidAmount(0) || money.ValidAmount(-1) || money.ValidAmount(money.MaxAmountMinor+1) {
		t.Fatal("out-of-range amounts must be invalid")
	}
	if !money.ValidAmount(1) || !money.ValidAmount(money.MaxAmountMinor) {
		t.Fatal("valid amounts rejected")
	}
}

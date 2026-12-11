// Package money implements the decimal money format used by Spendwise.
//
// Amounts are stored and transported as integer minor units (kopecks) so that
// no rounding error can ever appear in a financial report. This package is the
// single implementation of the parsing/formatting rules; the ledger domain and
// the HTTP gateway both use it.
package money

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrInvalidAmount is wrapped by every amount parsing error.
var ErrInvalidAmount = errors.New("invalid amount")

// MaxAmountMinor is the upper bound of a single amount: 1 000 000 000.00.
const MaxAmountMinor int64 = 100_000_000_000

// ParseAmountMajor converts a decimal money string ("1250.75") into minor
// units (125075). Zero, one or two fraction digits are accepted; exponent,
// group separators and other decorations are rejected, so a bank export can
// never be misinterpreted silently.
func ParseAmountMajor(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("%w: empty value", ErrInvalidAmount)
	}

	negative := false
	switch s[0] {
	case '-':
		negative = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return 0, fmt.Errorf("%w: %q has no digits", ErrInvalidAmount, raw)
	}

	intPart, fracPart, hasDot := strings.Cut(s, ".")
	if intPart == "" {
		intPart = "0"
	}
	if !isDigits(intPart) {
		return 0, fmt.Errorf("%w: %q is not a decimal number", ErrInvalidAmount, raw)
	}
	if hasDot {
		if fracPart == "" || len(fracPart) > 2 || !isDigits(fracPart) {
			return 0, fmt.Errorf("%w: %q must have at most two fraction digits", ErrInvalidAmount, raw)
		}
		if len(fracPart) == 1 {
			fracPart += "0"
		}
	} else {
		fracPart = "00"
	}

	whole, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %q is out of range", ErrInvalidAmount, raw)
	}
	if whole > MaxAmountMinor/100 {
		return 0, fmt.Errorf("%w: %q exceeds the maximum of %s", ErrInvalidAmount, raw, FormatAmountMajor(MaxAmountMinor))
	}
	cents, err := strconv.ParseInt(fracPart, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %q is out of range", ErrInvalidAmount, raw)
	}

	minor := whole*100 + cents
	if minor > MaxAmountMinor {
		return 0, fmt.Errorf("%w: %q exceeds the maximum of %s", ErrInvalidAmount, raw, FormatAmountMajor(MaxAmountMinor))
	}
	if negative {
		minor = -minor
	}
	return minor, nil
}

// FormatAmountMajor renders minor units as a plain decimal string with exactly
// two fraction digits: 125075 -> "1250.75".
func FormatAmountMajor(minor int64) string {
	sign := ""
	if minor < 0 {
		sign = "-"
		minor = -minor
	}
	return fmt.Sprintf("%s%d.%02d", sign, minor/100, minor%100)
}

// ValidAmount reports whether the given minor amount may be stored.
func ValidAmount(minor int64) bool { return minor > 0 && minor <= MaxAmountMinor }

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

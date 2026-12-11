package domain

import (
	"math"

	"github.com/spendwise/spendwise/internal/platform/money"
)

// ErrInvalidAmount is wrapped by every amount parsing error.
var ErrInvalidAmount = money.ErrInvalidAmount

// MaxAmountMinor is the upper bound of a single amount: 1 000 000 000.00.
const MaxAmountMinor int64 = money.MaxAmountMinor

// ParseAmountMajor converts a decimal money string into minor units.
// The implementation is shared with the HTTP gateway (internal/platform/money).
func ParseAmountMajor(raw string) (int64, error) { return money.ParseAmountMajor(raw) }

// FormatAmountMajor renders minor units as a decimal string with two digits.
func FormatAmountMajor(minor int64) string { return money.FormatAmountMajor(minor) }

// FormatAmountCSV renders minor units for CSV exports.
func FormatAmountCSV(minor int64) string { return money.FormatAmountMajor(minor) }

// ValidAmount reports whether the given minor amount may be stored.
func ValidAmount(minor int64) bool { return money.ValidAmount(minor) }

// UsagePercent returns spent/limit in percent, rounded to two decimals.
// A non-positive limit means "no budget" and yields 0.
func UsagePercent(spent, limit int64) float64 {
	if limit <= 0 {
		return 0
	}
	pct := float64(spent) / float64(limit) * 100
	return math.Round(pct*100) / 100
}

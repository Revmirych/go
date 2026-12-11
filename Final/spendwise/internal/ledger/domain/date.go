package domain

import (
	"fmt"
	"time"
)

// DateLayout is the canonical calendar-date format used by the API and CSV.
const DateLayout = "2006-01-02"

// PeriodLayout is the canonical month format ("2026-12") used by budgets.
const PeriodLayout = "2006-01"

var (
	minDate = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	maxDate = time.Date(2100, 12, 31, 0, 0, 0, 0, time.UTC)
)

// ParseDate parses "YYYY-MM-DD" into a UTC midnight time.
func ParseDate(raw string) (time.Time, error) {
	t, err := time.Parse(DateLayout, raw)
	if err != nil {
		return time.Time{}, Validationf("date", "%q must be formatted as YYYY-MM-DD", raw)
	}
	t = t.UTC()
	if t.Before(minDate) || t.After(maxDate) {
		return time.Time{}, Validationf("date", "%q is outside the supported range 2000-01-01..2100-12-31", raw)
	}
	return t, nil
}

// MustParseDate parses a date and panics on failure. It is only used in tests
// and for constants.
func MustParseDate(raw string) time.Time {
	t, err := ParseDate(raw)
	if err != nil {
		panic(err)
	}
	return t
}

// FormatDate renders a time as "YYYY-MM-DD" in UTC.
func FormatDate(t time.Time) string { return t.UTC().Format(DateLayout) }

// FormatPeriod renders a time as "YYYY-MM" in UTC.
func FormatPeriod(t time.Time) string { return t.UTC().Format(PeriodLayout) }

// MonthStart returns the first day of the month of t (UTC).
func MonthStart(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// MonthEnd returns the first day of the next month (exclusive upper bound).
func MonthEnd(t time.Time) time.Time { return MonthStart(t).AddDate(0, 1, 0) }

// ParsePeriod parses "YYYY-MM" into the first day of that month (UTC).
func ParsePeriod(raw string) (time.Time, error) {
	t, err := time.Parse(PeriodLayout, raw)
	if err != nil {
		return time.Time{}, Validationf("period", "%q must be formatted as YYYY-MM", raw)
	}
	t = t.UTC()
	if t.Before(MonthStart(minDate)) || t.After(MonthStart(maxDate)) {
		return time.Time{}, Validationf("period", "%q is outside the supported range", raw)
	}
	return t, nil
}

// NormalizePeriod truncates a time to the first day of its month (UTC).
func NormalizePeriod(t time.Time) time.Time { return MonthStart(t) }

// ValidateRange checks an inclusive from/to date range.
func ValidateRange(from, to time.Time) error {
	if from.IsZero() || to.IsZero() {
		return Validationf("range", "from and to dates are required")
	}
	if from.After(to) {
		return Validationf("range", "from (%s) must not be after to (%s)", FormatDate(from), FormatDate(to))
	}
	if to.Sub(from) > 366*24*time.Hour*5 {
		return Validationf("range", "the period must not exceed 5 years")
	}
	return nil
}

// DaysInclusive returns the number of calendar days between from and to.
func DaysInclusive(from, to time.Time) int {
	return int(to.Sub(from).Hours()/24) + 1
}

// DateRange labels an inclusive period.
type DateRange struct {
	From time.Time
	To   time.Time
}

// String renders the range for logs.
func (r DateRange) String() string {
	return fmt.Sprintf("%s..%s", FormatDate(r.From), FormatDate(r.To))
}

package domain

import "time"

// Budget is a monthly spending limit of one category.
type Budget struct {
	ID         string    `json:"id"`
	UserID     string    `json:"user_id"`
	Category   string    `json:"category"`
	Period     time.Time `json:"period"`
	LimitMinor int64     `json:"limit_minor"`
	Currency   string    `json:"currency"`
	SpentMinor int64     `json:"spent_minor"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// NewBudgetParams collects the raw input of a budget upsert.
type NewBudgetParams struct {
	Category   string
	Period     time.Time
	LimitMinor int64
	Currency   string
}

// NewBudget validates the input and builds a budget.
func NewBudget(p NewBudgetParams) (Budget, error) {
	category, err := normalizeCategory(p.Category)
	if err != nil {
		return Budget{}, err
	}
	if !ValidAmount(p.LimitMinor) {
		return Budget{}, Validationf("limit", "must be greater than 0 and at most %s", FormatAmountMajor(MaxAmountMinor))
	}
	currency, err := normalizeCurrency(p.Currency)
	if err != nil {
		return Budget{}, err
	}
	if p.Period.IsZero() {
		return Budget{}, Validationf("period", "is required")
	}
	period := MonthStart(p.Period)

	return Budget{
		Category:   category,
		Period:     period,
		LimitMinor: p.LimitMinor,
		Currency:   currency,
	}, nil
}

// Remaining returns what is left of the limit (negative when exceeded).
func (b Budget) Remaining() int64 { return b.LimitMinor - b.SpentMinor }

// UsagePercent returns how much of the limit is used, in percent.
func (b Budget) UsagePercent() float64 { return UsagePercent(b.SpentMinor, b.LimitMinor) }

// Exceeded reports whether spending is above the limit.
func (b Budget) Exceeded() bool { return b.LimitMinor > 0 && b.SpentMinor > b.LimitMinor }

// EnsureWithinBudget implements the central business rule: a new expense is
// rejected when it would push the category spending above its monthly limit.
// A limit of zero (or less) means "no budget configured" and always passes.
// Spending exactly the limit is allowed, only a strict overflow is rejected.
func EnsureWithinBudget(amountMinor, limitMinor, spentMinor int64) error {
	if limitMinor <= 0 {
		return nil
	}
	if spentMinor+amountMinor > limitMinor {
		return &BudgetExceededError{
			LimitMinor:  limitMinor,
			SpentMinor:  spentMinor,
			AmountMinor: amountMinor,
		}
	}
	return nil
}

// EnsureWithinBudgetFor is EnsureWithinBudget that also fills the category for
// a friendlier error message.
func EnsureWithinBudgetFor(category string, amountMinor, limitMinor, spentMinor int64) error {
	err := EnsureWithinBudget(amountMinor, limitMinor, spentMinor)
	if err == nil {
		return nil
	}
	if be, ok := err.(*BudgetExceededError); ok {
		be.Category = category
	}
	return err
}

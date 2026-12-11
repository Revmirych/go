package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Kind distinguishes money going out from money coming in.
type Kind string

const (
	// KindExpense is a spending transaction; budgets only apply to it.
	KindExpense Kind = "expense"
	// KindIncome is an incoming transaction.
	KindIncome Kind = "income"
)

// ParseKind validates a transaction kind; an empty value defaults to expense.
func ParseKind(raw string) (Kind, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(KindExpense):
		return KindExpense, nil
	case string(KindIncome):
		return KindIncome, nil
	default:
		return "", Validationf("kind", "must be %q or %q", KindExpense, KindIncome)
	}
}

// Source records where a transaction came from.
type Source string

const (
	SourceAPI    Source = "api"
	SourceSheets Source = "sheets"
	SourceCSV    Source = "csv"
)

// ParseSource normalises the transaction source.
func ParseSource(raw string) (Source, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(SourceAPI):
		return SourceAPI, nil
	case string(SourceSheets), "google_sheets", "sheet":
		return SourceSheets, nil
	case string(SourceCSV), "import":
		return SourceCSV, nil
	default:
		return "", Validationf("source", "must be one of api, sheets, csv")
	}
}

// DefaultCurrency is used when the client does not specify one.
const DefaultCurrency = "RUB"

// Transaction is a single money movement.
type Transaction struct {
	ID          string    `json:"id"`
	UserID      string    `json:"user_id"`
	Kind        Kind      `json:"kind"`
	AmountMinor int64     `json:"amount_minor"`
	Currency    string    `json:"currency"`
	Category    string    `json:"category"`
	Description string    `json:"description"`
	OccurredAt  time.Time `json:"occurred_at"`
	Source      Source    `json:"source"`
	CreatedAt   time.Time `json:"created_at"`
}

// NewTransactionParams collects the raw input of a new transaction.
type NewTransactionParams struct {
	Kind        string
	AmountMinor int64
	Currency    string
	Category    string
	Description string
	OccurredAt  time.Time
	Source      string
}

// NewTransaction validates the input and builds a transaction.
func NewTransaction(p NewTransactionParams) (Transaction, error) {
	kind, err := ParseKind(p.Kind)
	if err != nil {
		return Transaction{}, err
	}
	source, err := ParseSource(p.Source)
	if err != nil {
		return Transaction{}, err
	}
	if !ValidAmount(p.AmountMinor) {
		return Transaction{}, Validationf("amount", "must be greater than 0 and at most %s", FormatAmountMajor(MaxAmountMinor))
	}

	category, err := normalizeCategory(p.Category)
	if err != nil {
		return Transaction{}, err
	}
	currency, err := normalizeCurrency(p.Currency)
	if err != nil {
		return Transaction{}, err
	}
	description, err := normalizeDescription(p.Description)
	if err != nil {
		return Transaction{}, err
	}
	if p.OccurredAt.IsZero() {
		return Transaction{}, Validationf("occurred_at", "is required")
	}
	occurred := p.OccurredAt.UTC()
	if occurred.Before(minDate) || occurred.After(maxDate) {
		return Transaction{}, Validationf("occurred_at", "must be between 2000-01-01 and 2100-12-31")
	}

	return Transaction{
		Kind:        kind,
		AmountMinor: p.AmountMinor,
		Currency:    currency,
		Category:    category,
		Description: description,
		OccurredAt:  truncatedDate(occurred),
		Source:      source,
	}, nil
}

// Validate re-checks a persisted transaction.
func (t Transaction) Validate() error {
	if strings.TrimSpace(t.UserID) == "" {
		return Validationf("user_id", "is required")
	}
	_, err := NewTransaction(NewTransactionParams{
		Kind:        string(t.Kind),
		AmountMinor: t.AmountMinor,
		Currency:    t.Currency,
		Category:    t.Category,
		Description: t.Description,
		OccurredAt:  t.OccurredAt,
		Source:      string(t.Source),
	})
	return err
}

// Period returns the budget month of the transaction.
func (t Transaction) Period() time.Time { return MonthStart(t.OccurredAt) }

// TransactionFilter narrows a transaction query.
type TransactionFilter struct {
	UserID   string
	From     time.Time
	To       time.Time
	Category string
	Kind     Kind
	Limit    int
	Offset   int
}

// DefaultPageSize is used when the client does not send a limit.
const DefaultPageSize = 50

// MaxPageSize is the largest page a client may request.
const MaxPageSize = 500

// NormalizePage validates and clamps pagination parameters.
func NormalizePage(limit, offset int) (int, int, error) {
	if offset < 0 {
		return 0, 0, Validationf("offset", "must not be negative")
	}
	if limit == 0 {
		limit = DefaultPageSize
	}
	if limit < 0 {
		return 0, 0, Validationf("limit", "must be positive")
	}
	if limit > MaxPageSize {
		return 0, 0, Validationf("limit", "must not exceed %d", MaxPageSize)
	}
	return limit, offset, nil
}

// Validate checks the filter and applies defaults.
func (f *TransactionFilter) Validate() error {
	if !f.From.IsZero() && !f.To.IsZero() {
		if err := ValidateRange(f.From, f.To); err != nil {
			return err
		}
	}
	if f.Category != "" {
		if _, err := normalizeCategory(f.Category); err != nil {
			return err
		}
	}
	if f.Kind != "" {
		if _, err := ParseKind(string(f.Kind)); err != nil {
			return err
		}
	}
	limit, offset, err := NormalizePage(f.Limit, f.Offset)
	if err != nil {
		return err
	}
	f.Limit, f.Offset = limit, offset
	return nil
}

// CategoryReport is the per-category part of a summary.
type CategoryReport struct {
	Category          string  `json:"category"`
	SpentMinor        int64   `json:"spent_minor"`
	LimitMinor        int64   `json:"limit_minor"`
	RemainingMinor    int64   `json:"remaining_minor"`
	UsagePercent      float64 `json:"usage_percent"`
	Exceeded          bool    `json:"exceeded"`
	TransactionsCount int     `json:"transactions_count"`
}

// Summary is the aggregated report of a period.
type Summary struct {
	From              time.Time        `json:"from"`
	To                time.Time        `json:"to"`
	Currency          string           `json:"currency"`
	TotalSpentMinor   int64            `json:"total_spent_minor"`
	TotalIncomeMinor  int64            `json:"total_income_minor"`
	NetMinor          int64            `json:"net_minor"`
	BudgetLimitMinor  int64            `json:"budget_limit_minor"`
	BudgetSpentMinor  int64            `json:"budget_spent_minor"`
	BudgetUsage       float64          `json:"budget_usage_percent"`
	Categories        []CategoryReport `json:"categories"`
	TransactionsCount int              `json:"transactions_count"`
	GeneratedAt       time.Time        `json:"generated_at"`
}

// BudgetStatus reports the budget situation right after a transaction.
type BudgetStatus struct {
	HasBudget    bool    `json:"has_budget"`
	LimitMinor   int64   `json:"limit_minor"`
	SpentMinor   int64   `json:"spent_minor"`
	UsagePercent float64 `json:"usage_percent"`
	Exceeded     bool    `json:"exceeded"`
}

// NewBudgetStatus builds the status of a category after a successful write.
func NewBudgetStatus(limitMinor, spentBeforeMinor, amountMinor int64) BudgetStatus {
	if limitMinor <= 0 {
		return BudgetStatus{}
	}
	spentAfter := spentBeforeMinor + amountMinor
	return BudgetStatus{
		HasBudget:    true,
		LimitMinor:   limitMinor,
		SpentMinor:   spentAfter,
		UsagePercent: UsagePercent(spentAfter, limitMinor),
		Exceeded:     spentAfter > limitMinor,
	}
}

func normalizeCategory(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", Validationf("category", "is required")
	}
	if utf8.RuneCountInString(s) > 64 {
		return "", Validationf("category", "must be at most 64 characters")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", Validationf("category", "must not contain control characters")
		}
	}
	return s, nil
}

func normalizeDescription(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if utf8.RuneCountInString(s) > 255 {
		return "", Validationf("description", "must be at most 255 characters")
	}
	for _, r := range s {
		if unicode.IsControl(r) && r != '\t' {
			return "", Validationf("description", "must not contain control characters")
		}
	}
	return s, nil
}

func normalizeCurrency(raw string) (string, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return DefaultCurrency, nil
	}
	if len(s) != 3 {
		return "", Validationf("currency", "must be a three-letter ISO code such as RUB")
	}
	for _, r := range s {
		if r < 'A' || r > 'Z' {
			return "", Validationf("currency", "must be a three-letter ISO code such as RUB")
		}
	}
	return s, nil
}

func truncatedDate(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// CategoryLabel renders a category for logs and error messages.
func CategoryLabel(c string) string { return fmt.Sprintf("%q", c) }

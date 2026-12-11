package httpapi

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	authv1 "github.com/spendwise/spendwise/gen/go/auth/v1"
	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
)

func nowUTC() time.Time { return time.Now().UTC() }

// millisSince returns the elapsed milliseconds since start, rounded to 0.01.
func millisSince(start time.Time) float64 {
	elapsed := time.Since(start).Microseconds()
	return float64(elapsed) / 1000.0
}

func timestampToTime(ts *timestamppb.Timestamp) *time.Time {
	if ts == nil {
		return nil
	}
	t := ts.AsTime().UTC()
	return &t
}

// userJSON is the public representation of an account.
type userJSON struct {
	ID        string     `json:"id"`
	Email     string     `json:"email"`
	Name      string     `json:"name"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

func userFromProto(u *authv1.User) userJSON {
	if u == nil {
		return userJSON{}
	}
	return userJSON{
		ID:        u.GetId(),
		Email:     u.GetEmail(),
		Name:      u.GetName(),
		CreatedAt: timestampToTime(u.GetCreatedAt()),
	}
}

// budgetJSON is the public representation of a monthly budget.
type budgetJSON struct {
	ID           string     `json:"id"`
	Category     string     `json:"category"`
	Period       string     `json:"period"`
	Limit        Money      `json:"limit"`
	LimitMinor   int64      `json:"limit_minor"`
	Spent        Money      `json:"spent"`
	SpentMinor   int64      `json:"spent_minor"`
	UsagePercent float64    `json:"usage_percent"`
	Currency     string     `json:"currency"`
	CreatedAt    *time.Time `json:"created_at,omitempty"`
	UpdatedAt    *time.Time `json:"updated_at,omitempty"`
}

func budgetFromProto(b *ledgerv1.Budget) budgetJSON {
	if b == nil {
		return budgetJSON{}
	}
	return budgetJSON{
		ID:           b.GetId(),
		Category:     b.GetCategory(),
		Period:       b.GetPeriod(),
		Limit:        FromMinor(b.GetLimitMinor()),
		LimitMinor:   b.GetLimitMinor(),
		Spent:        FromMinor(b.GetSpentMinor()),
		SpentMinor:   b.GetSpentMinor(),
		UsagePercent: b.GetUsagePercent(),
		Currency:     b.GetCurrency(),
		CreatedAt:    timestampToTime(b.GetCreatedAt()),
		UpdatedAt:    timestampToTime(b.GetUpdatedAt()),
	}
}

// transactionJSON is the public representation of a transaction.
type transactionJSON struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Amount      Money      `json:"amount"`
	AmountMinor int64      `json:"amount_minor"`
	Currency    string     `json:"currency"`
	Category    string     `json:"category"`
	Description string     `json:"description"`
	Date        string     `json:"date"`
	Source      string     `json:"source"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
}

func transactionFromProto(t *ledgerv1.Transaction) transactionJSON {
	if t == nil {
		return transactionJSON{}
	}
	return transactionJSON{
		ID:          t.GetId(),
		Kind:        t.GetKind(),
		Amount:      FromMinor(t.GetAmountMinor()),
		AmountMinor: t.GetAmountMinor(),
		Currency:    t.GetCurrency(),
		Category:    t.GetCategory(),
		Description: t.GetDescription(),
		Date:        t.GetOccurredAt(),
		Source:      t.GetSource(),
		CreatedAt:   timestampToTime(t.GetCreatedAt()),
	}
}

// budgetStatusJSON reports the budget right after a write.
type budgetStatusJSON struct {
	HasBudget    bool    `json:"has_budget"`
	Limit        Money   `json:"limit"`
	LimitMinor   int64   `json:"limit_minor"`
	Spent        Money   `json:"spent"`
	SpentMinor   int64   `json:"spent_minor"`
	UsagePercent float64 `json:"usage_percent"`
	Exceeded     bool    `json:"exceeded"`
}

func budgetStatusFromProto(s *ledgerv1.BudgetStatus) budgetStatusJSON {
	if s == nil {
		return budgetStatusJSON{}
	}
	return budgetStatusJSON{
		HasBudget:    s.GetHasBudget(),
		Limit:        FromMinor(s.GetLimitMinor()),
		LimitMinor:   s.GetLimitMinor(),
		Spent:        FromMinor(s.GetSpentMinor()),
		SpentMinor:   s.GetSpentMinor(),
		UsagePercent: s.GetUsagePercent(),
		Exceeded:     s.GetExceeded(),
	}
}

// categoryReportJSON is one line of the report.
type categoryReportJSON struct {
	Category          string  `json:"category"`
	Spent             Money   `json:"spent"`
	SpentMinor        int64   `json:"spent_minor"`
	Limit             Money   `json:"limit"`
	LimitMinor        int64   `json:"limit_minor"`
	Remaining         Money   `json:"remaining"`
	RemainingMinor    int64   `json:"remaining_minor"`
	UsagePercent      float64 `json:"usage_percent"`
	Exceeded          bool    `json:"exceeded"`
	TransactionsCount int32   `json:"transactions_count"`
}

func categoryReportFromProto(c *ledgerv1.CategoryReport) categoryReportJSON {
	if c == nil {
		return categoryReportJSON{}
	}
	return categoryReportJSON{
		Category:          c.GetCategory(),
		Spent:             FromMinor(c.GetSpentMinor()),
		SpentMinor:        c.GetSpentMinor(),
		Limit:             FromMinor(c.GetLimitMinor()),
		LimitMinor:        c.GetLimitMinor(),
		Remaining:         FromMinor(c.GetRemainingMinor()),
		RemainingMinor:    c.GetRemainingMinor(),
		UsagePercent:      c.GetUsagePercent(),
		Exceeded:          c.GetExceeded(),
		TransactionsCount: c.GetTransactionsCount(),
	}
}

// budgetSummaryJSON is the budget block of the report.
type budgetSummaryJSON struct {
	Limit        Money   `json:"limit"`
	LimitMinor   int64   `json:"limit_minor"`
	Spent        Money   `json:"spent"`
	SpentMinor   int64   `json:"spent_minor"`
	UsagePercent float64 `json:"usage_percent"`
}

// summaryJSON is the report of a period.
type summaryJSON struct {
	From              string               `json:"from"`
	To                string               `json:"to"`
	Currency          string               `json:"currency"`
	TotalSpent        Money                `json:"total_spent"`
	TotalSpentMinor   int64                `json:"total_spent_minor"`
	TotalIncome       Money                `json:"total_income"`
	TotalIncomeMinor  int64                `json:"total_income_minor"`
	Net               Money                `json:"net"`
	NetMinor          int64                `json:"net_minor"`
	Budget            budgetSummaryJSON    `json:"budget"`
	Categories        []categoryReportJSON `json:"categories"`
	TransactionsCount int32                `json:"transactions_count"`
	GeneratedAt       *time.Time           `json:"generated_at,omitempty"`
	Cached            bool                 `json:"cached"`
}

func summaryFromProto(s *ledgerv1.Summary, cached bool) summaryJSON {
	if s == nil {
		return summaryJSON{Categories: []categoryReportJSON{}, Cached: cached}
	}
	categories := make([]categoryReportJSON, 0, len(s.GetCategories()))
	for _, c := range s.GetCategories() {
		categories = append(categories, categoryReportFromProto(c))
	}
	return summaryJSON{
		From:             s.GetFromDate(),
		To:               s.GetToDate(),
		Currency:         s.GetCurrency(),
		TotalSpent:       FromMinor(s.GetTotalSpentMinor()),
		TotalSpentMinor:  s.GetTotalSpentMinor(),
		TotalIncome:      FromMinor(s.GetTotalIncomeMinor()),
		TotalIncomeMinor: s.GetTotalIncomeMinor(),
		Net:              FromMinor(s.GetNetMinor()),
		NetMinor:         s.GetNetMinor(),
		Budget: budgetSummaryJSON{
			Limit:        FromMinor(s.GetBudgetLimitMinor()),
			LimitMinor:   s.GetBudgetLimitMinor(),
			Spent:        FromMinor(s.GetBudgetSpentMinor()),
			SpentMinor:   s.GetBudgetSpentMinor(),
			UsagePercent: s.GetBudgetUsagePercent(),
		},
		Categories:        categories,
		TransactionsCount: s.GetTransactionsCount(),
		GeneratedAt:       timestampToTime(s.GetGeneratedAt()),
		Cached:            cached,
	}
}

// bulkItemJSON is one item of a bulk response.
type bulkItemJSON struct {
	Index        int32             `json:"index"`
	Status       string            `json:"status"`
	Transaction  *transactionJSON  `json:"transaction,omitempty"`
	BudgetStatus *budgetStatusJSON `json:"budget_status,omitempty"`
	Code         string            `json:"code,omitempty"`
	Message      string            `json:"message,omitempty"`
}

// importErrorJSON is one rejected CSV line.
type importErrorJSON struct {
	Line    int32  `json:"line"`
	Message string `json:"message"`
	Raw     string `json:"raw"`
}

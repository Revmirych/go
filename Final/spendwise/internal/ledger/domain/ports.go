package domain

import (
	"context"
	"time"
)

// BudgetCheck is the callback the repository invokes inside its database
// transaction, once it has locked the budget row and computed the spending.
// Returning an error aborts the transaction, so a rejected expense is never
// written to the database.
type BudgetCheck func(limitMinor, spentMinor int64) error

// TransactionRepository persists transactions.
type TransactionRepository interface {
	// Create stores a transaction without any budget check.
	Create(ctx context.Context, t Transaction) (Transaction, error)
	// CreateWithBudgetCheck stores a transaction atomically: it locks the
	// budget of the transaction month, computes the current spending and
	// calls check before inserting.
	CreateWithBudgetCheck(ctx context.Context, t Transaction, check BudgetCheck) (Transaction, error)
	// List returns a page of transactions plus the total number of matches.
	List(ctx context.Context, f TransactionFilter) ([]Transaction, int, error)
	// Export returns every matching transaction ordered by date.
	Export(ctx context.Context, f TransactionFilter) ([]Transaction, error)
	// SpendingByCategory aggregates expenses of a period per category.
	SpendingByCategory(ctx context.Context, userID string, from, to time.Time) ([]SpendingByCategory, error)
	// Totals aggregates expense/income sums of a period.
	Totals(ctx context.Context, userID string, from, to time.Time) (Totals, error)
}

// BudgetRepository persists monthly budgets.
type BudgetRepository interface {
	// Upsert inserts a budget or updates the existing one for the same
	// user/category/month. The boolean reports whether a row was inserted.
	Upsert(ctx context.Context, b Budget) (Budget, bool, error)
	// List returns the budgets of a single month together with spending.
	List(ctx context.Context, userID string, period time.Time) ([]Budget, error)
	// ListRange returns the budgets of every month in [from, to].
	ListRange(ctx context.Context, userID string, from, to time.Time) ([]Budget, error)
	// Delete removes the budget of a category/month.
	Delete(ctx context.Context, userID, category string, period time.Time) error
}

// ReportCache caches generated summaries (implemented with Redis).
type ReportCache interface {
	Get(ctx context.Context, userID string, from, to time.Time) (Summary, bool, error)
	Set(ctx context.Context, userID string, from, to time.Time, s Summary) error
	Invalidate(ctx context.Context, userID string) error
}

// Clock abstracts time so tests can freeze it.
type Clock interface {
	Now() time.Time
}

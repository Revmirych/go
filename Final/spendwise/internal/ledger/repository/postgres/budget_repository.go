package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

// BudgetRepository is the PostgreSQL implementation of
// domain.BudgetRepository.
type BudgetRepository struct {
	pool *pgxpool.Pool
}

var _ domain.BudgetRepository = (*BudgetRepository)(nil)

// NewBudgetRepository builds the repository.
func NewBudgetRepository(pool *pgxpool.Pool) *BudgetRepository {
	return &BudgetRepository{pool: pool}
}

const budgetSelect = `
SELECT b.id::text, b.user_id::text, b.category, b.period_month, b.limit_minor, b.currency,
       b.created_at, b.updated_at,
       COALESCE((
           SELECT SUM(t.amount_minor)
           FROM transactions t
           WHERE t.user_id = b.user_id
             AND t.kind = 'expense'
             AND t.category = b.category
             AND t.occurred_at >= b.period_month
             AND t.occurred_at < b.period_month + INTERVAL '1 month'
       ), 0)::bigint AS spent_minor`

// Upsert inserts or updates the budget of a user/category/month.
// The second return value reports whether a new row was inserted (false means
// the existing budget was updated), which the gateway maps to 201 or 200.
func (r *BudgetRepository) Upsert(ctx context.Context, b domain.Budget) (domain.Budget, bool, error) {
	const q = `
INSERT INTO budgets (user_id, category, period_month, limit_minor, currency)
VALUES ($1, $2, $3::date, $4, $5)
ON CONFLICT (user_id, category, period_month)
DO UPDATE SET limit_minor = EXCLUDED.limit_minor,
              currency = EXCLUDED.currency,
              updated_at = now()
RETURNING id::text, (xmax = 0) AS inserted, created_at, updated_at`

	var (
		inserted bool
		id       string
		created  time.Time
		updated  time.Time
	)
	err := r.pool.QueryRow(ctx, q,
		b.UserID, b.Category, domain.FormatDate(b.Period), b.LimitMinor, b.Currency,
	).Scan(&id, &inserted, &created, &updated)
	if err != nil {
		return domain.Budget{}, false, mapError(err)
	}

	b.ID = id
	b.CreatedAt = created
	b.UpdatedAt = updated

	// Re-read the aggregate so that the response also carries the spending.
	stored, err := r.get(ctx, b.UserID, b.Category, b.Period)
	if err != nil {
		return domain.Budget{}, false, err
	}
	return stored, inserted, nil
}

// List returns the budgets of a month, enriched with the spent amount.
func (r *BudgetRepository) List(ctx context.Context, userID string, period time.Time) ([]domain.Budget, error) {
	q := budgetSelect + `
FROM budgets b
WHERE b.user_id = $1 AND b.period_month = $2::date
ORDER BY b.category`
	return r.query(ctx, q, userID, domain.FormatDate(period))
}

// ListRange returns every budget whose month is inside [from, to].
func (r *BudgetRepository) ListRange(ctx context.Context, userID string, from, to time.Time) ([]domain.Budget, error) {
	q := budgetSelect + `
FROM budgets b
WHERE b.user_id = $1 AND b.period_month >= $2::date AND b.period_month <= $3::date
ORDER BY b.period_month, b.category`
	return r.query(ctx, q, userID, domain.FormatDate(domain.MonthStart(from)), domain.FormatDate(domain.MonthStart(to)))
}

// Delete removes the budget of a month. It returns domain.ErrNotFound when
// there was nothing to delete.
func (r *BudgetRepository) Delete(ctx context.Context, userID, category string, period time.Time) error {
	tag, err := r.pool.Exec(ctx,
		`DELETE FROM budgets WHERE user_id = $1 AND category = $2 AND period_month = $3::date`,
		userID, category, domain.FormatDate(period),
	)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() == 0 {
		return notFound()
	}
	return nil
}

func (r *BudgetRepository) get(ctx context.Context, userID, category string, period time.Time) (domain.Budget, error) {
	q := budgetSelect + `
FROM budgets b
WHERE b.user_id = $1 AND b.category = $2 AND b.period_month = $3::date`
	items, err := r.query(ctx, q, userID, category, domain.FormatDate(period))
	if err != nil {
		return domain.Budget{}, err
	}
	if len(items) == 0 {
		return domain.Budget{}, notFound()
	}
	return items[0], nil
}

func (r *BudgetRepository) query(ctx context.Context, q string, args ...any) ([]domain.Budget, error) {
	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()

	out := make([]domain.Budget, 0, 8)
	for rows.Next() {
		var b domain.Budget
		if err := rows.Scan(&b.ID, &b.UserID, &b.Category, &b.Period, &b.LimitMinor, &b.Currency,
			&b.CreatedAt, &b.UpdatedAt, &b.SpentMinor); err != nil {
			return nil, mapError(err)
		}
		b.Period = b.Period.UTC()
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, mapError(err)
	}
	return out, nil
}

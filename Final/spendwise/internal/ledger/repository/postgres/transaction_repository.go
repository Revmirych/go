package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

// TransactionRepository is the PostgreSQL implementation of
// domain.TransactionRepository.
type TransactionRepository struct {
	pool *pgxpool.Pool
}

var _ domain.TransactionRepository = (*TransactionRepository)(nil)

// NewTransactionRepository builds the repository.
func NewTransactionRepository(pool *pgxpool.Pool) *TransactionRepository {
	return &TransactionRepository{pool: pool}
}

const insertTransactionSQL = `
INSERT INTO transactions (user_id, kind, amount_minor, currency, category, description, occurred_at, source)
VALUES ($1, $2, $3, $4, $5, $6, $7::date, $8)
RETURNING id::text, created_at`

// Create inserts a transaction without touching the budget.
func (r *TransactionRepository) Create(ctx context.Context, t domain.Transaction) (domain.Transaction, error) {
	row := r.pool.QueryRow(ctx, insertTransactionSQL,
		t.UserID, string(t.Kind), t.AmountMinor, t.Currency, t.Category, t.Description,
		domain.FormatDate(t.OccurredAt), string(t.Source),
	)
	if err := row.Scan(&t.ID, &t.CreatedAt); err != nil {
		return domain.Transaction{}, mapError(err)
	}
	return t, nil
}

// CreateWithBudgetCheck runs the whole "check the limit, then insert" sequence
// inside one database transaction. The budget row is locked with FOR UPDATE,
// so two concurrent requests of the same category/month cannot both slip
// through the limit check.
func (r *TransactionRepository) CreateWithBudgetCheck(ctx context.Context, t domain.Transaction, check domain.BudgetCheck) (domain.Transaction, error) {
	monthStart := domain.FormatDate(domain.MonthStart(t.OccurredAt))
	monthEnd := domain.FormatDate(domain.MonthEnd(t.OccurredAt))

	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var limit int64
		err := tx.QueryRow(ctx, `
			SELECT limit_minor
			FROM budgets
			WHERE user_id = $1 AND category = $2 AND period_month = $3::date
			FOR UPDATE`, t.UserID, t.Category, monthStart).Scan(&limit)

		hasBudget := true
		if errors.Is(err, pgx.ErrNoRows) {
			hasBudget = false
			limit = 0
		} else if err != nil {
			return err
		}

		var spent int64
		if hasBudget {
			if err := tx.QueryRow(ctx, `
				SELECT COALESCE(SUM(amount_minor), 0)::bigint
				FROM transactions
				WHERE user_id = $1 AND kind = 'expense' AND category = $2
				  AND occurred_at >= $3::date AND occurred_at < $4::date`,
				t.UserID, t.Category, monthStart, monthEnd,
			).Scan(&spent); err != nil {
				return err
			}
		}

		if check != nil {
			if err := check(limit, spent); err != nil {
				return err
			}
		}

		return tx.QueryRow(ctx, insertTransactionSQL,
			t.UserID, string(t.Kind), t.AmountMinor, t.Currency, t.Category, t.Description,
			domain.FormatDate(t.OccurredAt), string(t.Source),
		).Scan(&t.ID, &t.CreatedAt)
	})
	if err != nil {
		return domain.Transaction{}, mapError(err)
	}
	return t, nil
}

func transactionFilters(f domain.TransactionFilter) (string, []any) {
	var (
		conditions []string
		args       []any
	)
	args = append(args, f.UserID)
	conditions = append(conditions, "user_id = $1")

	next := 2
	if !f.From.IsZero() {
		conditions = append(conditions, "occurred_at >= $"+itoa(next)+"::date")
		args = append(args, domain.FormatDate(f.From))
		next++
	}
	if !f.To.IsZero() {
		conditions = append(conditions, "occurred_at <= $"+itoa(next)+"::date")
		args = append(args, domain.FormatDate(f.To))
		next++
	}
	if f.Category != "" {
		conditions = append(conditions, "category = $"+itoa(next))
		args = append(args, f.Category)
		next++
	}
	if f.Kind != "" {
		conditions = append(conditions, "kind = $"+itoa(next))
		args = append(args, string(f.Kind))
		next++
	}
	return " WHERE " + strings.Join(conditions, " AND "), args
}

// List returns a page of transactions and the total number of matches.
func (r *TransactionRepository) List(ctx context.Context, f domain.TransactionFilter) ([]domain.Transaction, int, error) {
	return r.list(ctx, f, true)
}

// Export returns all matching transactions ordered chronologically.
func (r *TransactionRepository) Export(ctx context.Context, f domain.TransactionFilter) ([]domain.Transaction, error) {
	items, _, err := r.list(ctx, f, false)
	return items, err
}

func (r *TransactionRepository) list(ctx context.Context, f domain.TransactionFilter, paginate bool) ([]domain.Transaction, int, error) {
	where, args := transactionFilters(f)

	var total int
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*)::int FROM transactions"+where, args...).Scan(&total); err != nil {
		return nil, 0, mapError(err)
	}

	query := `SELECT id::text, user_id::text, kind, amount_minor, currency, category, description,
	                 occurred_at, source, created_at
	          FROM transactions` + where
	if paginate {
		query += " ORDER BY occurred_at DESC, created_at DESC, id LIMIT $" + itoa(len(args)+1) + " OFFSET $" + itoa(len(args)+2)
		args = append(args, f.Limit, f.Offset)
	} else {
		query += " ORDER BY occurred_at ASC, created_at ASC, id"
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, mapError(err)
	}
	defer rows.Close()

	items, err := scanTransactions(rows)
	if err != nil {
		return nil, 0, mapError(err)
	}
	return items, total, nil
}

// SpendingByCategory aggregates expenses of a period per category.
func (r *TransactionRepository) SpendingByCategory(ctx context.Context, userID string, from, to time.Time) ([]domain.SpendingByCategory, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT category, COALESCE(SUM(amount_minor), 0)::bigint, COUNT(*)::int
		FROM transactions
		WHERE user_id = $1 AND kind = 'expense'
		  AND occurred_at >= $2::date AND occurred_at <= $3::date
		GROUP BY category
		ORDER BY 2 DESC, category`,
		userID, domain.FormatDate(from), domain.FormatDate(to))
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()

	var out []domain.SpendingByCategory
	for rows.Next() {
		var item domain.SpendingByCategory
		if err := rows.Scan(&item.Category, &item.Spent, &item.Count); err != nil {
			return nil, mapError(err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, mapError(err)
	}
	return out, nil
}

// Totals aggregates expenses, income and the transaction count of a period.
func (r *TransactionRepository) Totals(ctx context.Context, userID string, from, to time.Time) (domain.Totals, error) {
	var t domain.Totals
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount_minor) FILTER (WHERE kind = 'expense'), 0)::bigint,
		       COALESCE(SUM(amount_minor) FILTER (WHERE kind = 'income'), 0)::bigint,
		       COUNT(*)::int
		FROM transactions
		WHERE user_id = $1 AND occurred_at >= $2::date AND occurred_at <= $3::date`,
		userID, domain.FormatDate(from), domain.FormatDate(to),
	).Scan(&t.SpentMinor, &t.IncomeMinor, &t.Count)
	if err != nil {
		return domain.Totals{}, mapError(err)
	}
	return t, nil
}

func scanTransactions(rows pgx.Rows) ([]domain.Transaction, error) {
	items := make([]domain.Transaction, 0, 16)
	for rows.Next() {
		var (
			t          domain.Transaction
			kind       string
			source     string
			occurredAt time.Time
		)
		if err := rows.Scan(&t.ID, &t.UserID, &kind, &t.AmountMinor, &t.Currency, &t.Category,
			&t.Description, &occurredAt, &source, &t.CreatedAt); err != nil {
			return nil, err
		}
		t.Kind = domain.Kind(kind)
		t.Source = domain.Source(source)
		t.OccurredAt = occurredAt.UTC()
		items = append(items, t)
	}
	return items, rows.Err()
}

func itoa(v int) string {
	const digits = "0123456789"
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = digits[v%10]
		v /= 10
	}
	return string(buf[i:])
}

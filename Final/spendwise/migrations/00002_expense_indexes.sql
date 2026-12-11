-- +goose Up
-- Indexes that make the report and budget-check queries cheap once a user has
-- a few hundred thousand transactions.
-- +goose StatementBegin
CREATE INDEX transactions_expenses_by_user_idx
    ON transactions (user_id, occurred_at, category)
    WHERE kind = 'expense';

CREATE INDEX budgets_user_period_idx
    ON budgets (user_id, period_month);
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS transactions_expenses_by_user_idx;
DROP INDEX IF EXISTS budgets_user_period_idx;

-- +goose Up
-- +goose StatementBegin
CREATE TABLE users (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email         text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    name          text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE budgets (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    category     text NOT NULL CHECK (length(btrim(category)) > 0),
    period_month date NOT NULL CHECK (EXTRACT(DAY FROM period_month) = 1),
    limit_minor  bigint NOT NULL CHECK (limit_minor > 0),
    currency     char(3) NOT NULL DEFAULT 'RUB',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT budgets_user_category_period_key UNIQUE (user_id, category, period_month)
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE transactions (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind         text NOT NULL DEFAULT 'expense' CHECK (kind IN ('expense', 'income')),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency     char(3) NOT NULL DEFAULT 'RUB',
    category     text NOT NULL CHECK (length(btrim(category)) > 0),
    description  text NOT NULL DEFAULT '',
    occurred_at  date NOT NULL,
    source       text NOT NULL DEFAULT 'api' CHECK (source IN ('api', 'sheets', 'csv')),
    created_at   timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX transactions_user_occurred_idx ON transactions (user_id, occurred_at DESC);
CREATE INDEX transactions_user_category_occurred_idx ON transactions (user_id, category, occurred_at);
CREATE INDEX transactions_user_kind_occurred_idx ON transactions (user_id, kind, occurred_at);
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS transactions;
DROP TABLE IF EXISTS budgets;
DROP TABLE IF EXISTS users;

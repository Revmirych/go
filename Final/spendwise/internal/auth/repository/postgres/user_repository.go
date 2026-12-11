package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/spendwise/spendwise/internal/auth/domain"
)

// UserRepository is the PostgreSQL implementation of domain.Repository.
type UserRepository struct {
	pool *pgxpool.Pool
}

var _ domain.Repository = (*UserRepository)(nil)

// NewUserRepository builds the repository.
func NewUserRepository(pool *pgxpool.Pool) *UserRepository {
	return &UserRepository{pool: pool}
}

// CreateUser inserts a user and returns the stored row.
func (r *UserRepository) CreateUser(ctx context.Context, u domain.User) (domain.User, error) {
	const q = `
INSERT INTO users (email, password_hash, name)
VALUES ($1, $2, $3)
RETURNING id::text, created_at`

	err := r.pool.QueryRow(ctx, q, u.Email, u.PasswordHash, u.Name).Scan(&u.ID, &u.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.User{}, fmt.Errorf("%w: %s", domain.ErrUserExists, u.Email)
		}
		return domain.User{}, mapError(err)
	}
	u.CreatedAt = u.CreatedAt.UTC()
	return u, nil
}

// UserByEmail looks a user up by e-mail.
func (r *UserRepository) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	return r.queryOne(ctx, `
SELECT id::text, email, name, password_hash, created_at
FROM users WHERE email = $1`, email)
}

// UserByID looks a user up by id.
func (r *UserRepository) UserByID(ctx context.Context, id string) (domain.User, error) {
	return r.queryOne(ctx, `
SELECT id::text, email, name, password_hash, created_at
FROM users WHERE id = $1::uuid`, id)
}

func (r *UserRepository) queryOne(ctx context.Context, query string, args ...any) (domain.User, error) {
	var (
		u         domain.User
		createdAt time.Time
	)
	err := r.pool.QueryRow(ctx, query, args...).Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &createdAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, fmt.Errorf("%w: record does not exist", domain.ErrNotFound)
		}
		return domain.User{}, mapError(err)
	}
	u.CreatedAt = createdAt.UTC()
	return u, nil
}

func mapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, domain.ErrValidation) || errors.Is(err, domain.ErrNotFound) ||
		errors.Is(err, domain.ErrUserExists) || errors.Is(err, domain.ErrUnauthorized) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "22P02" || pgErr.Code == "23514") {
		return fmt.Errorf("%w: %s", domain.ErrValidation, pgErr.Message)
	}
	return fmt.Errorf("%w: %s", domain.ErrInternal, err.Error())
}

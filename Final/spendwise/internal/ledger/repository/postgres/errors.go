// Package postgres implements the ledger repositories on top of PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

// mapError converts driver errors into domain sentinel errors so that the
// transport layer can map them to the right status code.
func mapError(err error) error {
	if err == nil {
		return nil
	}
	// Domain errors raised inside a transaction (for example the budget rule)
	// must pass through untouched.
	if errors.Is(err, domain.ErrValidation) ||
		errors.Is(err, domain.ErrNotFound) ||
		errors.Is(err, domain.ErrAlreadyExists) ||
		errors.Is(err, domain.ErrUnauthorized) ||
		errors.Is(err, domain.ErrBudgetExceeded) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			return fmt.Errorf("%w: %s", domain.ErrAlreadyExists, pgErr.ConstraintName)
		case "23503": // foreign_key_violation
			return fmt.Errorf("%w: referenced record does not exist", domain.ErrValidation)
		case "23514", "22001", "22P02": // check / string length / invalid text
			return fmt.Errorf("%w: %s", domain.ErrValidation, pgErr.Message)
		}
	}
	return fmt.Errorf("%w: %s", domain.ErrInternal, err.Error())
}

// notFound builds the canonical "record does not exist" error.
func notFound() error {
	return fmt.Errorf("%w: record does not exist", domain.ErrNotFound)
}

// isUniqueViolation reports whether the error is a PostgreSQL unique violation.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func placeholders(start, count int) string {
	if count <= 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < count; i++ {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "$%d", start+i)
	}
	return b.String()
}

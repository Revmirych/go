package domain

import (
	"errors"
	"fmt"
)

// Sentinel errors of the ledger domain. Transports translate them into HTTP
// status codes / gRPC codes, which keeps the domain free of transport details.
var (
	ErrValidation     = errors.New("validation failed")
	ErrNotFound       = errors.New("not found")
	ErrAlreadyExists  = errors.New("already exists")
	ErrUnauthorized   = errors.New("unauthorized")
	ErrBudgetExceeded = errors.New("budget exceeded")
	ErrInternal       = errors.New("internal error")
)

// Machine readable error codes returned by the HTTP API.
const (
	CodeValidation     = "validation_error"
	CodeNotFound       = "not_found"
	CodeAlreadyExists  = "already_exists"
	CodeUnauthorized   = "unauthorized"
	CodeBudgetExceeded = "budget_exceeded"
	CodeInternal       = "internal_error"
	CodeCanceled       = "canceled"
	CodeUnavailable    = "unavailable"
)

// ValidationError describes a single invalid field.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("%s: %s", ErrValidation.Error(), e.Message)
	}
	return fmt.Sprintf("%s: %s: %s", ErrValidation.Error(), e.Field, e.Message)
}

// Unwrap allows errors.Is(err, ErrValidation).
func (e *ValidationError) Unwrap() error { return ErrValidation }

// Validationf builds a ValidationError.
func Validationf(field, format string, args ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// BudgetExceededError carries everything the client needs to render a useful
// message when the budget rule rejects a transaction.
type BudgetExceededError struct {
	Category    string
	LimitMinor  int64
	SpentMinor  int64
	AmountMinor int64
}

func (e *BudgetExceededError) Error() string {
	return fmt.Sprintf(
		"%s: category %q limit %s, already spent %s, requested %s",
		ErrBudgetExceeded.Error(), e.Category,
		FormatAmountMajor(e.LimitMinor), FormatAmountMajor(e.SpentMinor),
		FormatAmountMajor(e.AmountMinor),
	)
}

// Unwrap allows errors.Is(err, ErrBudgetExceeded).
func (e *BudgetExceededError) Unwrap() error { return ErrBudgetExceeded }

// Details renders the error as key/value pairs for transport metadata.
func (e *BudgetExceededError) Details() map[string]string {
	return map[string]string{
		"category":     e.Category,
		"limit":        FormatAmountMajor(e.LimitMinor),
		"spent":        FormatAmountMajor(e.SpentMinor),
		"requested":    FormatAmountMajor(e.AmountMinor),
		"limit_minor":  fmt.Sprintf("%d", e.LimitMinor),
		"spent_minor":  fmt.Sprintf("%d", e.SpentMinor),
		"amount_minor": fmt.Sprintf("%d", e.AmountMinor),
	}
}

// ErrorCode maps a domain error to the machine readable code used by the API.
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrValidation):
		return CodeValidation
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrAlreadyExists):
		return CodeAlreadyExists
	case errors.Is(err, ErrUnauthorized):
		return CodeUnauthorized
	case errors.Is(err, ErrBudgetExceeded):
		return CodeBudgetExceeded
	default:
		return CodeInternal
	}
}

// PublicMessage renders an error for the API response: validation errors are
// reduced to their message (without the internal prefix) and budget overflows
// get a human readable explanation. Unknown errors are hidden.
func PublicMessage(err error) string {
	if err == nil {
		return ""
	}

	var ve *ValidationError
	if errors.As(err, &ve) {
		if ve.Field == "" {
			return ve.Message
		}
		return fmt.Sprintf("%s: %s", ve.Field, ve.Message)
	}

	var be *BudgetExceededError
	if errors.As(err, &be) {
		return fmt.Sprintf(
			"budget exceeded for category %q: limit %s, already spent %s, requested %s",
			be.Category, FormatAmountMajor(be.LimitMinor),
			FormatAmountMajor(be.SpentMinor), FormatAmountMajor(be.AmountMinor),
		)
	}

	switch {
	case errors.Is(err, ErrNotFound):
		return "record does not exist"
	case errors.Is(err, ErrAlreadyExists):
		return "record already exists"
	case errors.Is(err, ErrUnauthorized):
		return "authentication required"
	case errors.Is(err, ErrInternal):
		return "internal error"
	default:
		return err.Error()
	}
}

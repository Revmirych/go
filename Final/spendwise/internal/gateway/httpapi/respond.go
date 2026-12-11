// Package httpapi is the HTTP layer of the gateway: routing, request
// validation, JWT middleware and the mapping of gRPC results to JSON.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/spendwise/spendwise/internal/platform/money"
)

// maxBodyBytes bounds a JSON request body.
const maxBodyBytes = 1 << 20

// maxUploadBytes bounds a CSV upload.
const maxUploadBytes = 5 << 20

// Money is an amount of money in the JSON API: it accepts both a number
// (1250.75) and a string ("1250.75") and always exposes the exact minor-unit
// value, so Google Sheets can send whatever the cell contains.
type Money struct {
	Minor int64
	Set   bool
	Err   error
}

// UnmarshalJSON implements json.Unmarshaler.
func (m *Money) UnmarshalJSON(data []byte) error {
	m.Set = true
	raw := strings.TrimSpace(string(data))
	if raw == "null" {
		m.Set = false
		return nil
	}

	if strings.HasPrefix(raw, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			m.Err = fmt.Errorf("must be a number")
			return nil
		}
		raw = s
	}

	minor, err := money.ParseAmountMajor(raw)
	if err != nil {
		m.Err = err
		return nil
	}
	m.Minor = minor
	return nil
}

// MarshalJSON renders the amount as a JSON number with two decimals.
func (m Money) MarshalJSON() ([]byte, error) {
	return []byte(money.FormatAmountMajor(m.Minor)), nil
}

// FromMinor builds a Money from minor units.
func FromMinor(minor int64) Money { return Money{Minor: minor, Set: true} }

// amountJSON is the pair of fields used by every response object.
type amountJSON struct {
	Amount      Money `json:"amount"`
	AmountMinor int64 `json:"amount_minor"`
}

func newAmount(minor int64) amountJSON {
	return amountJSON{Amount: FromMinor(minor), AmountMinor: minor}
}

// errorEnvelope is the single error format of the whole API.
type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Details map[string]string `json:"details,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		// The status line is already sent, nothing else can be done.
		return
	}
}

func writeError(w http.ResponseWriter, status int, code, message string, details map[string]string) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{Code: code, Message: message, Details: details}})
}

// decodeJSON decodes a JSON request body into dst.
func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	if err := decoder.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("request body is required")
		}
		return fmt.Errorf("invalid JSON body: %s", err)
	}
	// Reject trailing garbage such as two JSON objects glued together.
	if err := decoder.Decode(&struct{}{}); err != nil && !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

// parseDate normalises a date string to YYYY-MM-DD.
func parseDate(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		raw = t.UTC().Format("2006-01-02")
	}
	t, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return "", fmt.Errorf("must be formatted as YYYY-MM-DD")
	}
	if t.Year() < 2000 || t.Year() > 2100 {
		return "", fmt.Errorf("must be between 2000-01-01 and 2100-12-31")
	}
	return t.Format("2006-01-02"), nil
}

// parsePeriod validates a "YYYY-MM" month.
func parsePeriod(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	t, err := time.Parse("2006-01", raw)
	if err != nil {
		return "", fmt.Errorf("must be formatted as YYYY-MM")
	}
	return t.Format("2006-01"), nil
}

// parseQueryInt reads an optional integer query parameter.
func parseQueryInt(r *http.Request, key string, def int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return def, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return v, nil
}

// parseQueryBool reads an optional boolean query parameter.
func parseQueryBool(r *http.Request, key string, def bool) (bool, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return def, nil
	}
	switch strings.ToLower(raw) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be a boolean", key)
	}
}

// validationError accumulates field errors.
type validationError struct {
	fields map[string]string
}

func newValidationError() *validationError {
	return &validationError{fields: make(map[string]string, 2)}
}

func (v *validationError) add(field, message string) {
	if _, exists := v.fields[field]; !exists {
		v.fields[field] = message
	}
}

func (v *validationError) empty() bool { return len(v.fields) == 0 }

func (v *validationError) err() error {
	if v.empty() {
		return nil
	}
	for field, message := range v.fields {
		return fmt.Errorf("%s: %s", field, message)
	}
	return nil
}

// details renders the field errors as the "details" object of the envelope.
func (v *validationError) details() map[string]string {
	out := make(map[string]string, len(v.fields))
	for k, val := range v.fields {
		out[k] = val
	}
	return out
}

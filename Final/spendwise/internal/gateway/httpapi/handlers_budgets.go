package httpapi

import (
	"net/http"
	"strings"
	"time"

	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
)

// budgetRequest is the body of POST /api/budgets. Both "amount" and "limit"
// are accepted because Google Sheets users tend to use either word.
type budgetRequest struct {
	Category string `json:"category"`
	Period   string `json:"period"`
	Amount   Money  `json:"amount"`
	Limit    Money  `json:"limit"`
	Currency string `json:"currency"`
}

func (a *API) handleCreateBudget(w http.ResponseWriter, r *http.Request) {
	var req budgetRequest
	if err := decodeJSON(r, &req); err != nil {
		a.writeDecodeError(w, err)
		return
	}

	validation := newValidationError()

	category := strings.TrimSpace(req.Category)
	switch {
	case category == "":
		validation.add("category", "is required")
	case len([]rune(category)) > 64:
		validation.add("category", "must be at most 64 characters long")
	}

	amount := req.Amount
	if !amount.Set {
		amount = req.Limit
	}
	switch {
	case !amount.Set:
		validation.add("amount", "is required")
	case amount.Err != nil:
		validation.add("amount", amount.Err.Error())
	case amount.Minor <= 0:
		validation.add("amount", "must be greater than 0")
	}

	period, err := parsePeriod(req.Period)
	if err != nil {
		validation.add("period", err.Error())
	}

	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency != "" && len(currency) != 3 {
		validation.add("currency", "must be a three-letter ISO code such as RUB")
	}

	if !validation.empty() {
		a.badRequest(w, validation.details())
		return
	}

	resp, err := a.ledger.CreateBudget(r.Context(), &ledgerv1.CreateBudgetRequest{
		Category:   category,
		Period:     period,
		LimitMinor: amount.Minor,
		Currency:   currency,
	})
	if err != nil {
		a.grpcError(w, r, err, "ledger.CreateBudget")
		return
	}

	status := http.StatusOK
	if resp.GetCreated() {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{
		"budget":  budgetFromProto(resp.GetBudget()),
		"created": resp.GetCreated(),
	})
}

func (a *API) handleListBudgets(w http.ResponseWriter, r *http.Request) {
	period, err := parsePeriod(r.URL.Query().Get("period"))
	if err != nil {
		a.badRequest(w, map[string]string{"period": err.Error()})
		return
	}

	resp, err := a.ledger.ListBudgets(r.Context(), &ledgerv1.ListBudgetsRequest{Period: period})
	if err != nil {
		a.grpcError(w, r, err, "ledger.ListBudgets")
		return
	}

	items := make([]budgetJSON, 0, len(resp.GetItems()))
	for _, item := range resp.GetItems() {
		items = append(items, budgetFromProto(item))
	}

	effective := period
	if effective == "" {
		effective = nowUTC().Format("2006-01")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"period": effective,
		"items":  items,
	})
}

func (a *API) handleGetBudget(w http.ResponseWriter, r *http.Request) {
	category := strings.TrimSpace(r.PathValue("category"))
	if category == "" {
		a.badRequest(w, map[string]string{"category": "is required"})
		return
	}
	period, err := parsePeriod(r.URL.Query().Get("period"))
	if err != nil {
		a.badRequest(w, map[string]string{"period": err.Error()})
		return
	}

	resp, err := a.ledger.ListBudgets(r.Context(), &ledgerv1.ListBudgetsRequest{Period: period})
	if err != nil {
		a.grpcError(w, r, err, "ledger.ListBudgets")
		return
	}

	for _, item := range resp.GetItems() {
		if item.GetCategory() == category {
			writeJSON(w, http.StatusOK, map[string]any{"budget": budgetFromProto(item)})
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "budget does not exist",
		map[string]string{"category": category, "period": period})
}

func (a *API) handleDeleteBudget(w http.ResponseWriter, r *http.Request) {
	category := strings.TrimSpace(r.PathValue("category"))
	period, err := parsePeriod(r.URL.Query().Get("period"))
	if err != nil {
		a.badRequest(w, map[string]string{"period": err.Error()})
		return
	}
	if category == "" {
		a.badRequest(w, map[string]string{"category": "is required"})
		return
	}

	if _, err := a.ledger.DeleteBudget(r.Context(), &ledgerv1.DeleteBudgetRequest{
		Category: category,
		Period:   period,
	}); err != nil {
		a.grpcError(w, r, err, "ledger.DeleteBudget")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// budgetPeriodOf returns the month of a date, used by the report CSV.
func budgetPeriodOf(t time.Time) string { return t.UTC().Format("2006-01") }

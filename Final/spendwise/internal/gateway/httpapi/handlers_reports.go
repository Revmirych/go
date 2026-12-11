package httpapi

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
)

func (a *API) handleSummary(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	from, err := parseDate(query.Get("from"))
	if err != nil {
		a.badRequest(w, map[string]string{"from": err.Error()})
		return
	}
	to, err := parseDate(query.Get("to"))
	if err != nil {
		a.badRequest(w, map[string]string{"to": err.Error()})
		return
	}
	if from == "" || to == "" {
		a.badRequest(w, map[string]string{
			"from": "is required",
			"to":   "is required",
		})
		return
	}

	refresh, err := parseQueryBool(r, "refresh", false)
	if err != nil {
		a.badRequest(w, map[string]string{"refresh": err.Error()})
		return
	}

	resp, err := a.ledger.GetSummary(r.Context(), &ledgerv1.GetSummaryRequest{
		FromDate: from,
		ToDate:   to,
		Refresh:  refresh,
	})
	if err != nil {
		a.grpcError(w, r, err, "ledger.GetSummary")
		return
	}

	cacheState := "MISS"
	if resp.GetCached() {
		cacheState = "HIT"
	}
	w.Header().Set("X-Cache", cacheState)
	writeJSON(w, http.StatusOK, summaryFromProto(resp.GetSummary(), resp.GetCached()))
}

// handleSummaryCSV renders the category part of the report as CSV, which is
// what the Google Sheets "Report" tab consumes.
func (a *API) handleSummaryCSV(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	from, err := parseDate(query.Get("from"))
	if err != nil {
		a.badRequest(w, map[string]string{"from": err.Error()})
		return
	}
	to, err := parseDate(query.Get("to"))
	if err != nil {
		a.badRequest(w, map[string]string{"to": err.Error()})
		return
	}
	if from == "" || to == "" {
		a.badRequest(w, map[string]string{"from": "is required", "to": "is required"})
		return
	}

	refresh, err := parseQueryBool(r, "refresh", false)
	if err != nil {
		a.badRequest(w, map[string]string{"refresh": err.Error()})
		return
	}

	resp, err := a.ledger.GetSummary(r.Context(), &ledgerv1.GetSummaryRequest{
		FromDate: from,
		ToDate:   to,
		Refresh:  refresh,
	})
	if err != nil {
		a.grpcError(w, r, err, "ledger.GetSummary")
		return
	}

	summary := summaryFromProto(resp.GetSummary(), resp.GetCached())

	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF")
	writer := csv.NewWriter(&buf)

	_ = writer.Write([]string{"category", "spent", "limit", "remaining", "usage_percent", "exceeded", "transactions_count"})
	for _, category := range summary.Categories {
		_ = writer.Write([]string{
			category.Category,
			moneyString(category.SpentMinor),
			moneyString(category.LimitMinor),
			moneyString(category.RemainingMinor),
			strconv.FormatFloat(category.UsagePercent, 'f', 2, 64),
			strconv.FormatBool(category.Exceeded),
			strconv.Itoa(int(category.TransactionsCount)),
		})
	}
	_ = writer.Write([]string{
		"TOTAL",
		moneyString(summary.TotalSpentMinor),
		moneyString(summary.Budget.LimitMinor),
		moneyString(summary.Budget.LimitMinor - summary.Budget.SpentMinor),
		strconv.FormatFloat(summary.Budget.UsagePercent, 'f', 2, 64),
		strconv.FormatBool(summary.Budget.LimitMinor > 0 && summary.Budget.SpentMinor > summary.Budget.LimitMinor),
		strconv.Itoa(int(summary.TransactionsCount)),
	})
	writer.Flush()
	if err := writer.Error(); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot render the report", nil)
		return
	}

	filename := fmt.Sprintf("summary_%s_%s.csv", from, to)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote(filename))
	if resp.GetCached() {
		w.Header().Set("X-Cache", "HIT")
	} else {
		w.Header().Set("X-Cache", "MISS")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func moneyString(minor int64) string {
	return strings.TrimSpace(FromMinor(minor).String())
}

// String renders the amount as a decimal string.
func (m Money) String() string {
	formatted, err := m.MarshalJSON()
	if err != nil {
		return "0.00"
	}
	return string(formatted)
}

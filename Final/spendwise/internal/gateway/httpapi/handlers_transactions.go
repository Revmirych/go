package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
)

// transactionRequest is the body of POST /api/transactions.
// "date" and "occurred_at" are synonyms; both are accepted so a Google Sheets
// column named either way works without changes to the script.
type transactionRequest struct {
	Amount      Money  `json:"amount"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Date        string `json:"date"`
	OccurredAt  string `json:"occurred_at"`
	Kind        string `json:"kind"`
	Currency    string `json:"currency"`
	Source      string `json:"source"`
}

// toProto validates the request and converts it to a gRPC message.
func (req transactionRequest) toProto(prefix string) (*ledgerv1.CreateTransactionRequest, map[string]string) {
	fields := map[string]string{}

	switch {
	case !req.Amount.Set:
		fields[prefix+"amount"] = "is required"
	case req.Amount.Err != nil:
		fields[prefix+"amount"] = req.Amount.Err.Error()
	case req.Amount.Minor <= 0:
		fields[prefix+"amount"] = "must be greater than 0"
	}

	category := strings.TrimSpace(req.Category)
	switch {
	case category == "":
		fields[prefix+"category"] = "is required"
	case len([]rune(category)) > 64:
		fields[prefix+"category"] = "must be at most 64 characters long"
	}

	if len([]rune(req.Description)) > 255 {
		fields[prefix+"description"] = "must be at most 255 characters long"
	}

	rawDate := req.Date
	if strings.TrimSpace(rawDate) == "" {
		rawDate = req.OccurredAt
	}
	date, err := parseDate(rawDate)
	if err != nil {
		fields[prefix+"date"] = err.Error()
	}

	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	switch kind {
	case "":
		kind = "expense"
	case "expense", "income":
	default:
		fields[prefix+"kind"] = `must be "expense" or "income"`
	}

	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency != "" && len(currency) != 3 {
		fields[prefix+"currency"] = "must be a three-letter ISO code such as RUB"
	}

	source := strings.ToLower(strings.TrimSpace(req.Source))

	if len(fields) > 0 {
		return nil, fields
	}

	return &ledgerv1.CreateTransactionRequest{
		Kind:        kind,
		AmountMinor: req.Amount.Minor,
		Currency:    currency,
		Category:    category,
		Description: strings.TrimSpace(req.Description),
		OccurredAt:  date,
		Source:      source,
	}, nil
}

func (a *API) handleCreateTransaction(w http.ResponseWriter, r *http.Request) {
	var req transactionRequest
	if err := decodeJSON(r, &req); err != nil {
		a.writeDecodeError(w, err)
		return
	}

	protoReq, fields := req.toProto("")
	if len(fields) > 0 {
		a.badRequest(w, fields)
		return
	}

	resp, err := a.ledger.CreateTransaction(r.Context(), protoReq)
	if err != nil {
		a.grpcError(w, r, err, "ledger.CreateTransaction")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"transaction":   transactionFromProto(resp.GetTransaction()),
		"budget_status": budgetStatusFromProto(resp.GetBudgetStatus()),
	})
}

func (a *API) handleListTransactions(w http.ResponseWriter, r *http.Request) {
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

	limit, err := parseQueryInt(r, "limit", 0)
	if err != nil {
		a.badRequest(w, map[string]string{"limit": err.Error()})
		return
	}
	offset, err := parseQueryInt(r, "offset", 0)
	if err != nil {
		a.badRequest(w, map[string]string{"offset": err.Error()})
		return
	}

	kind := strings.ToLower(strings.TrimSpace(query.Get("kind")))
	if kind != "" && kind != "expense" && kind != "income" {
		a.badRequest(w, map[string]string{"kind": `must be "expense" or "income"`})
		return
	}

	resp, err := a.ledger.ListTransactions(r.Context(), &ledgerv1.ListTransactionsRequest{
		FromDate: from,
		ToDate:   to,
		Category: strings.TrimSpace(query.Get("category")),
		Kind:     kind,
		Limit:    int32(limit),
		Offset:   int32(offset),
	})
	if err != nil {
		a.grpcError(w, r, err, "ledger.ListTransactions")
		return
	}

	items := make([]transactionJSON, 0, len(resp.GetItems()))
	for _, item := range resp.GetItems() {
		items = append(items, transactionFromProto(item))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  resp.GetTotal(),
		"limit":  resp.GetLimit(),
		"offset": resp.GetOffset(),
	})
}

// bulkCreateRequest is the body of POST /api/transactions/bulk.
type bulkCreateRequest struct {
	Items []transactionRequest `json:"items"`
}

const maxBulkItems = 500

func (a *API) handleBulkCreate(w http.ResponseWriter, r *http.Request) {
	var req bulkCreateRequest
	if err := decodeJSON(r, &req); err != nil {
		a.writeDecodeError(w, err)
		return
	}

	fields := map[string]string{}
	switch {
	case len(req.Items) == 0:
		fields["items"] = "must not be empty"
	case len(req.Items) > maxBulkItems:
		fields["items"] = fmt.Sprintf("must not contain more than %d items", maxBulkItems)
	}
	if len(fields) > 0 {
		a.badRequest(w, fields)
		return
	}

	protoItems := make([]*ledgerv1.TransactionInput, 0, len(req.Items))
	for i, item := range req.Items {
		protoReq, itemFields := item.toProto(fmt.Sprintf("items[%d].", i))
		if len(itemFields) > 0 {
			for field, message := range itemFields {
				fields[field] = message
			}
			continue
		}
		protoItems = append(protoItems, &ledgerv1.TransactionInput{
			Kind:        protoReq.GetKind(),
			AmountMinor: protoReq.GetAmountMinor(),
			Currency:    protoReq.GetCurrency(),
			Category:    protoReq.GetCategory(),
			Description: protoReq.GetDescription(),
			OccurredAt:  protoReq.GetOccurredAt(),
		})
	}
	if len(fields) > 0 {
		a.badRequest(w, fields)
		return
	}

	resp, err := a.ledger.BulkCreateTransactions(r.Context(), &ledgerv1.BulkCreateTransactionsRequest{Items: protoItems})
	if err != nil {
		a.grpcError(w, r, err, "ledger.BulkCreateTransactions")
		return
	}

	items := make([]bulkItemJSON, 0, len(resp.GetItems()))
	for _, item := range resp.GetItems() {
		out := bulkItemJSON{
			Index:   item.GetIndex(),
			Status:  item.GetStatus(),
			Code:    item.GetErrorCode(),
			Message: item.GetErrorMessage(),
		}
		if t := item.GetTransaction(); t != nil {
			converted := transactionFromProto(t)
			out.Transaction = &converted
		}
		if s := item.GetBudgetStatus(); s != nil {
			converted := budgetStatusFromProto(s)
			out.BudgetStatus = &converted
		}
		items = append(items, out)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"total":    resp.GetTotal(),
		"accepted": resp.GetAccepted(),
		"rejected": resp.GetRejected(),
		"items":    items,
	})
}

func (a *API) handleImportCSV(w http.ResponseWriter, r *http.Request) {
	dryRun, err := parseQueryBool(r, "dry_run", false)
	if err != nil {
		a.badRequest(w, map[string]string{"dry_run": err.Error()})
		return
	}

	data, err := readCSVBody(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
		return
	}

	resp, err := a.ledger.ImportTransactionsCSV(r.Context(), &ledgerv1.ImportTransactionsCSVRequest{
		CsvData: data,
		DryRun:  dryRun,
	})
	if err != nil {
		a.grpcError(w, r, err, "ledger.ImportTransactionsCSV")
		return
	}

	importErrors := make([]importErrorJSON, 0, len(resp.GetErrors()))
	for _, item := range resp.GetErrors() {
		importErrors = append(importErrors, importErrorJSON{
			Line:    item.GetLine(),
			Message: item.GetMessage(),
			Raw:     item.GetRaw(),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"total":    resp.GetTotal(),
		"imported": resp.GetImported(),
		"failed":   resp.GetFailed(),
		"dry_run":  resp.GetDryRun(),
		"errors":   importErrors,
	})
}

// readCSVBody accepts either a raw CSV body or a multipart upload with the
// file in the "file" field.
func readCSVBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	contentType := r.Header.Get("Content-Type")

	if strings.HasPrefix(contentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
			return nil, fmt.Errorf("cannot parse multipart form: %w", err)
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			return nil, errors.New(`multipart body must contain a "file" field with the CSV document`)
		}
		defer file.Close()
		if header.Size > maxUploadBytes {
			return nil, fmt.Errorf("file must not exceed %d bytes", maxUploadBytes)
		}
		data, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
		if err != nil {
			return nil, fmt.Errorf("cannot read uploaded file: %w", err)
		}
		if len(data) > maxUploadBytes {
			return nil, fmt.Errorf("file must not exceed %d bytes", maxUploadBytes)
		}
		return data, nil
	}

	reader := http.MaxBytesReader(w, r.Body, maxUploadBytes)
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("cannot read CSV body: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("request body with a CSV document is required")
	}
	return data, nil
}

func (a *API) handleExportCSV(w http.ResponseWriter, r *http.Request) {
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

	kind := strings.ToLower(strings.TrimSpace(query.Get("kind")))
	if kind != "" && kind != "expense" && kind != "income" {
		a.badRequest(w, map[string]string{"kind": `must be "expense" or "income"`})
		return
	}

	resp, err := a.ledger.ExportTransactionsCSV(r.Context(), &ledgerv1.ExportTransactionsCSVRequest{
		FromDate: from,
		ToDate:   to,
		Category: strings.TrimSpace(query.Get("category")),
		Kind:     kind,
	})
	if err != nil {
		a.grpcError(w, r, err, "ledger.ExportTransactionsCSV")
		return
	}

	filename := resp.GetFilename()
	if filename == "" {
		filename = "transactions.csv"
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote(filename))
	w.Header().Set("X-Row-Count", strconv.Itoa(int(resp.GetRows())))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(resp.GetCsvData())
}

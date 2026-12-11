package domain

// ImportError describes one rejected CSV line.
type ImportError struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
	Raw     string `json:"raw"`
}

// ImportReport is the result of a CSV import.
type ImportReport struct {
	Total    int           `json:"total"`
	Imported int           `json:"imported"`
	Failed   int           `json:"failed"`
	Errors   []ImportError `json:"errors"`
	DryRun   bool          `json:"dry_run"`
}

// Statuses of a bulk item.
const (
	BulkStatusCreated  = "created"
	BulkStatusRejected = "rejected"
)

// BulkItemResult is the outcome of a single item of a bulk request.
type BulkItemResult struct {
	Index        int          `json:"index"`
	Status       string       `json:"status"`
	Transaction  *Transaction `json:"transaction,omitempty"`
	BudgetStatus BudgetStatus `json:"budget_status"`
	Code         string       `json:"code,omitempty"`
	Message      string       `json:"message,omitempty"`
}

// BulkSummary is the result of a bulk request.
type BulkSummary struct {
	Total    int              `json:"total"`
	Accepted int              `json:"accepted"`
	Rejected int              `json:"rejected"`
	Items    []BulkItemResult `json:"items"`
}

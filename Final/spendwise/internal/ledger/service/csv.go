package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

// maxImportErrors bounds the error list returned by an import; the counters
// still report the real number of rejected lines.
const maxImportErrors = 50

// csvColumn describes the position of a known column.
type csvColumn int

const (
	colUnknown csvColumn = iota
	colDate
	colCategory
	colAmount
	colDescription
	colKind
)

// headerAliases maps a normalised header cell to a column.
var headerAliases = map[string]csvColumn{
	"date":            colDate,
	"occurred_at":     colDate,
	"transactiondate": colDate,
	"дата":            colDate,
	"category":        colCategory,
	"категория":       colCategory,
	"amount":          colAmount,
	"sum":             colAmount,
	"сумма":           colAmount,
	"description":     colDescription,
	"comment":         colDescription,
	"описание":        colDescription,
	"комментарий":     colDescription,
	"kind":            colKind,
	"type":            colKind,
	"тип":             colKind,
}

// defaultColumnOrder is used when the file has no header row.
var defaultColumnOrder = []csvColumn{colDate, colCategory, colAmount, colDescription, colKind}

// ImportCSV parses a CSV document and stores every valid row. Invalid rows are
// collected into a report instead of aborting the import, and the budget rule
// is applied to each row exactly as it is for a single transaction.
func (s *Service) ImportCSV(ctx context.Context, userID string, data []byte, dryRun bool) (domain.ImportReport, error) {
	if err := requireUser(userID); err != nil {
		return domain.ImportReport{}, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return domain.ImportReport{}, domain.Validationf("file", "is empty")
	}
	if int64(len(data)) > s.csvMaxBytes {
		return domain.ImportReport{}, domain.Validationf("file", "must not exceed %d bytes", s.csvMaxBytes)
	}

	records, err := readCSV(data)
	if err != nil {
		return domain.ImportReport{}, err
	}
	if len(records) == 0 {
		return domain.ImportReport{}, domain.Validationf("file", "does not contain any data rows")
	}
	if len(records) > MaxCSVRows+1 {
		return domain.ImportReport{}, domain.Validationf("file", "must not contain more than %d rows", MaxCSVRows)
	}

	columns, start := detectColumns(records[0])
	if !hasRequiredColumns(columns) {
		start = 0
		columns = defaultColumns()
	}

	report := domain.ImportReport{DryRun: dryRun}
	imported := 0

	for i := start; i < len(records); i++ {
		record := records[i]
		line := i + 1

		if isEmptyRecord(record) {
			continue
		}
		report.Total++

		input, perr := buildImportInput(record, columns)
		if perr != nil {
			addImportError(&report, line, perr, record)
			continue
		}

		if dryRun {
			if _, err := s.buildTransaction(userID, input); err != nil {
				addImportError(&report, line, err, record)
				continue
			}
			imported++
			continue
		}

		if _, _, err := s.createTransaction(ctx, userID, input); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return domain.ImportReport{}, err
			}
			addImportError(&report, line, err, record)
			continue
		}
		imported++
	}

	report.Imported = imported
	report.Failed = report.Total - imported

	if !dryRun && imported > 0 {
		s.invalidateCache(ctx, userID)
	}
	s.log.Info("csv import finished",
		slog.String("user_id", userID),
		slog.Int("total", report.Total),
		slog.Int("imported", report.Imported),
		slog.Int("failed", report.Failed),
		slog.Bool("dry_run", dryRun),
	)
	return report, nil
}

// ExportCSV renders the matching transactions as a CSV document.
func (s *Service) ExportCSV(ctx context.Context, userID string, f domain.TransactionFilter) ([]byte, string, int, error) {
	if err := requireUser(userID); err != nil {
		return nil, "", 0, err
	}
	f.UserID = userID
	if err := f.Validate(); err != nil {
		return nil, "", 0, err
	}

	items, err := s.tx.Export(ctx, f)
	if err != nil {
		return nil, "", 0, err
	}

	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF") // BOM keeps Excel and Google Sheets happy with UTF-8.
	writer := csv.NewWriter(&buf)

	header := []string{"date", "category", "kind", "amount", "description"}
	if err := writer.Write(header); err != nil {
		return nil, "", 0, fmt.Errorf("%w: render csv header: %s", domain.ErrInternal, err)
	}
	for _, t := range items {
		row := []string{
			domain.FormatDate(t.OccurredAt),
			t.Category,
			string(t.Kind),
			domain.FormatAmountCSV(t.AmountMinor),
			t.Description,
		}
		if err := writer.Write(row); err != nil {
			return nil, "", 0, fmt.Errorf("%w: render csv row: %s", domain.ErrInternal, err)
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, "", 0, fmt.Errorf("%w: render csv: %s", domain.ErrInternal, err)
	}

	return buf.Bytes(), csvFilename(f), len(items), nil
}

func csvFilename(f domain.TransactionFilter) string {
	switch {
	case !f.From.IsZero() && !f.To.IsZero():
		return fmt.Sprintf("transactions_%s_%s.csv", domain.FormatDate(f.From), domain.FormatDate(f.To))
	case !f.From.IsZero():
		return fmt.Sprintf("transactions_from_%s.csv", domain.FormatDate(f.From))
	case !f.To.IsZero():
		return fmt.Sprintf("transactions_to_%s.csv", domain.FormatDate(f.To))
	default:
		return "transactions.csv"
	}
}

// readCSV detects the delimiter and returns all records.
func readCSV(data []byte) ([][]string, error) {
	delimiter := detectDelimiter(data)

	reader := csv.NewReader(bytes.NewReader(data))
	reader.Comma = delimiter
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true
	reader.LazyQuotes = true

	records, err := reader.ReadAll()
	if err != nil {
		return nil, domain.Validationf("file", "cannot be parsed as CSV: %s", err)
	}

	out := make([][]string, 0, len(records))
	for _, record := range records {
		clean := make([]string, len(record))
		for i, cell := range record {
			clean[i] = strings.TrimSpace(strings.TrimPrefix(cell, "\uFEFF"))
		}
		out = append(out, clean)
	}
	return out, nil
}

// detectDelimiter inspects the first line and picks the most frequent
// separator among comma, semicolon and tab.
func detectDelimiter(data []byte) rune {
	line := data
	if idx := bytes.IndexAny(data, "\r\n"); idx >= 0 {
		line = data[:idx]
	}
	best, bestCount := ',', 0
	for _, candidate := range []rune{',', ';', '\t'} {
		if count := bytes.Count(line, []byte(string(candidate))); count > bestCount {
			best, bestCount = candidate, count
		}
	}
	return best
}

// detectColumns recognises a header row. It returns the column map and the
// index of the first data record.
func detectColumns(first []string) (map[csvColumn]int, int) {
	columns := make(map[csvColumn]int, len(first))
	for i, cell := range first {
		key := strings.ToLower(strings.TrimSpace(cell))
		key = strings.ReplaceAll(key, " ", "")
		if col, ok := headerAliases[key]; ok {
			if _, exists := columns[col]; !exists {
				columns[col] = i
			}
		}
	}
	if len(columns) < 2 {
		return nil, 0
	}
	return columns, 1
}

func hasRequiredColumns(columns map[csvColumn]int) bool {
	if columns == nil {
		return false
	}
	for _, required := range []csvColumn{colDate, colCategory, colAmount} {
		if _, ok := columns[required]; !ok {
			return false
		}
	}
	return true
}

func defaultColumns() map[csvColumn]int {
	columns := make(map[csvColumn]int, len(defaultColumnOrder))
	for i, col := range defaultColumnOrder {
		columns[col] = i
	}
	return columns
}

func buildImportInput(record []string, columns map[csvColumn]int) (TransactionInput, error) {
	dateRaw, err := cell(record, columns, colDate)
	if err != nil {
		return TransactionInput{}, domain.Validationf("date", "column is missing")
	}
	occurred, err := parseCSVDate(dateRaw)
	if err != nil {
		return TransactionInput{}, err
	}

	category, err := cell(record, columns, colCategory)
	if err != nil {
		return TransactionInput{}, domain.Validationf("category", "column is missing")
	}
	amountRaw, err := cell(record, columns, colAmount)
	if err != nil {
		return TransactionInput{}, domain.Validationf("amount", "column is missing")
	}
	amount, err := parseCSVAmount(amountRaw)
	if err != nil {
		return TransactionInput{}, err
	}

	description := ""
	if _, ok := columns[colDescription]; ok {
		description = strings.TrimSpace(record[columns[colDescription]])
	}
	kind := ""
	if idx, ok := columns[colKind]; ok && idx < len(record) {
		kind = strings.TrimSpace(record[idx])
	}

	return TransactionInput{
		Kind:        kind,
		AmountMinor: amount,
		Category:    category,
		Description: description,
		OccurredAt:  domain.FormatDate(occurred),
		Source:      string(domain.SourceCSV),
	}, nil
}

func cell(record []string, columns map[csvColumn]int, col csvColumn) (string, error) {
	idx, ok := columns[col]
	if !ok || idx >= len(record) {
		return "", io.EOF
	}
	return strings.TrimSpace(record[idx]), nil
}

// parseCSVDate accepts ISO dates, Russian dotted dates and RFC3339 timestamps.
func parseCSVDate(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, domain.Validationf("date", "is empty")
	}
	layouts := []string{
		domain.DateLayout,
		"02.01.2006",
		"02/01/2006",
		"2006/01/02",
		time.RFC3339,
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return domain.ParseDate(t.UTC().Format(domain.DateLayout))
		}
	}
	return time.Time{}, domain.Validationf("date", "%q is not a supported date", raw)
}

// parseCSVAmount accepts "1250.75", "1 250,75", "-1500" and similar bank
// export formats and returns a positive amount in minor units.
func parseCSVAmount(raw string) (int64, error) {
	normalized := strings.TrimSpace(raw)
	normalized = strings.ReplaceAll(normalized, "\u00a0", "")
	normalized = strings.ReplaceAll(normalized, " ", "")
	normalized = strings.ReplaceAll(normalized, "₽", "")
	normalized = strings.ReplaceAll(normalized, "RUB", "")
	if strings.Contains(normalized, ",") && !strings.Contains(normalized, ".") {
		normalized = strings.ReplaceAll(normalized, ",", ".")
	} else {
		normalized = strings.ReplaceAll(normalized, ",", "")
	}
	if normalized == "" {
		return 0, domain.Validationf("amount", "is empty")
	}

	minor, err := domain.ParseAmountMajor(strings.TrimPrefix(normalized, "+"))
	if err != nil {
		return 0, domain.Validationf("amount", "%q is not a valid amount", raw)
	}
	if minor < 0 {
		minor = -minor
	}
	if !domain.ValidAmount(minor) {
		return 0, domain.Validationf("amount", "must be greater than 0")
	}
	return minor, nil
}

func isEmptyRecord(record []string) bool {
	for _, cell := range record {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

func addImportError(report *domain.ImportReport, line int, err error, record []string) {
	if len(report.Errors) < maxImportErrors {
		report.Errors = append(report.Errors, domain.ImportError{
			Line:    line,
			Message: domain.PublicMessage(err),
			Raw:     strings.Join(record, ","),
		})
	}
}

// ImportSummaryLine renders a short human readable summary (used in logs).
func ImportSummaryLine(r domain.ImportReport) string {
	return strconv.Itoa(r.Imported) + " imported, " + strconv.Itoa(r.Failed) + " rejected"
}

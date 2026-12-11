package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spendwise/spendwise/internal/ledger/domain"
	"github.com/spendwise/spendwise/internal/ledger/service"
)

func TestImportCSVWithHeaderAndSemicolon(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	csvData := strings.Join([]string{
		"date;category;amount;description;kind",
		"2026-03-01;Продукты;1 500,50;Пятёрочка;",
		"02.03.2026;Кафе;350;Кофе;expense",
		"2026-03-03;Зарплата;100000;Аванс;income",
		"",
	}, "\r\n")

	report, err := svc.ImportCSV(context.Background(), "user-1", []byte(csvData), false)
	if err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	if report.Total != 3 || report.Imported != 3 || report.Failed != 0 {
		t.Fatalf("report = %+v", report)
	}
	if txRepo.count() != 3 {
		t.Fatalf("stored = %d", txRepo.count())
	}

	items, _, err := svc.ListTransactions(context.Background(), "user-1", domain.TransactionFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var income domain.Transaction
	for _, item := range items {
		if item.Kind == domain.KindIncome {
			income = item
		}
	}
	if income.AmountMinor != 10_000_000 {
		t.Fatalf("income amount = %d", income.AmountMinor)
	}
	if income.Source != domain.SourceCSV {
		t.Fatalf("source = %q, want csv", income.Source)
	}
}

func TestImportCSVWithoutHeader(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	csvData := "2026-03-05,Продукты,750.25,Хлеб\n2026-03-06,Транспорт,120,\n"

	report, err := svc.ImportCSV(context.Background(), "user-1", []byte(csvData), false)
	if err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	if report.Imported != 2 || report.Failed != 0 {
		t.Fatalf("report = %+v", report)
	}
	if txRepo.count() != 2 {
		t.Fatalf("stored = %d", txRepo.count())
	}
}

func TestImportCSVReorderedColumns(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	csvData := "amount,description,date,category\n99.99,Тест,2026-03-07,Книги\n"

	report, err := svc.ImportCSV(context.Background(), "user-1", []byte(csvData), false)
	if err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	if report.Imported != 1 {
		t.Fatalf("report = %+v", report)
	}
	if txRepo.items[0].Category != "Книги" || txRepo.items[0].AmountMinor != 9999 {
		t.Fatalf("transaction = %+v", txRepo.items[0])
	}
}

func TestImportCSVCollectsErrors(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	csvData := strings.Join([]string{
		"date,category,amount,description",
		"2026-03-01,Продукты,100,ok",
		"not-a-date,Продукты,100,bad date",
		"2026-03-02,Продукты,abc,bad amount",
		"2026-03-03,,100,empty category",
		"2026-03-04,Продукты,-50,negative",
	}, "\n")

	report, err := svc.ImportCSV(context.Background(), "user-1", []byte(csvData), false)
	if err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	// The negative amount is treated as an expense of 50.00 (bank exports
	// write spending as a negative number), so it is imported too.
	if report.Total != 5 || report.Imported != 2 || report.Failed != 3 {
		t.Fatalf("report = %+v", report)
	}
	if len(report.Errors) != 3 {
		t.Fatalf("errors = %d", len(report.Errors))
	}
	if report.Errors[0].Line != 3 || report.Errors[1].Line != 4 || report.Errors[2].Line != 5 {
		t.Fatalf("line numbers = %d, %d, %d", report.Errors[0].Line, report.Errors[1].Line, report.Errors[2].Line)
	}
	if report.Errors[0].Message == "" || report.Errors[0].Raw == "" {
		t.Fatalf("error must carry a message and the raw row: %+v", report.Errors[0])
	}
	if txRepo.count() != 2 {
		t.Fatalf("stored = %d, want 2", txRepo.count())
	}
}

func TestImportCSVDryRunDoesNotWrite(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	csvData := "date,category,amount\n2026-03-01,Продукты,100\n2026-03-02,Кафе,bad\n"

	report, err := svc.ImportCSV(context.Background(), "user-1", []byte(csvData), true)
	if err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	if !report.DryRun || report.Imported != 1 || report.Failed != 1 {
		t.Fatalf("report = %+v", report)
	}
	if txRepo.count() != 0 {
		t.Fatalf("dry run wrote %d rows", txRepo.count())
	}
}

func TestImportCSVBudgetRejectionIsReported(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	txRepo.limits["Продукты"] = 1_000_000 // 10 000.00
	csvData := "date,category,amount\n2026-03-01,Продукты,4000\n2026-03-02,Продукты,7000\n"

	report, err := svc.ImportCSV(context.Background(), "user-1", []byte(csvData), false)
	if err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	if report.Imported != 1 || report.Failed != 1 {
		t.Fatalf("report = %+v", report)
	}
	if !strings.Contains(report.Errors[0].Message, "budget exceeded") {
		t.Fatalf("message = %q", report.Errors[0].Message)
	}
	if txRepo.count() != 1 {
		t.Fatalf("stored = %d", txRepo.count())
	}
}

func TestImportCSVInputValidation(t *testing.T) {
	t.Parallel()

	svc, _, _, _ := newService(t)

	if _, err := svc.ImportCSV(context.Background(), "user-1", nil, false); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("empty file: error = %v", err)
	}

	big := make([]byte, 2<<20)
	for i := range big {
		big[i] = 'a'
	}
	if _, err := svc.ImportCSV(context.Background(), "user-1", big, false); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("oversized file: error = %v", err)
	}

	var rows strings.Builder
	rows.WriteString("date,category,amount\n")
	for i := 0; i < service.MaxCSVRows+2; i++ {
		rows.WriteString("2026-03-01,Кафе,10\n")
	}
	if _, err := svc.ImportCSV(context.Background(), "user-1", []byte(rows.String()), false); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("too many rows: error = %v", err)
	}
}

func TestExportCSV(t *testing.T) {
	t.Parallel()

	svc, _, _, _ := newService(t)
	ctx := context.Background()

	if _, _, err := svc.CreateTransaction(ctx, "user-1", service.TransactionInput{
		AmountMinor: 150_050, Category: "Продукты", Description: "Пятёрочка", OccurredAt: "2026-03-01",
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := svc.CreateTransaction(ctx, "user-1", service.TransactionInput{
		Kind: "income", AmountMinor: 100_000, Category: "Зарплата", OccurredAt: "2026-03-02",
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	data, filename, rows, err := svc.ExportCSV(ctx, "user-1", domain.TransactionFilter{
		From: domain.MustParseDate("2026-03-01"),
		To:   domain.MustParseDate("2026-03-31"),
	})
	if err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if rows != 2 {
		t.Fatalf("rows = %d", rows)
	}
	if filename != "transactions_2026-03-01_2026-03-31.csv" {
		t.Fatalf("filename = %q", filename)
	}
	body := string(data)
	if !strings.Contains(body, "date,category,kind,amount,description") {
		t.Fatalf("missing header: %q", body)
	}
	if !strings.Contains(body, "2026-03-01,Продукты,expense,1500.50,Пятёрочка") {
		t.Fatalf("missing row: %q", body)
	}
	if !strings.Contains(body, "2026-03-02,Зарплата,income,1000.00,") {
		t.Fatalf("missing income row: %q", body)
	}
}

func TestExportCSVFilename(t *testing.T) {
	t.Parallel()

	svc, _, _, _ := newService(t)
	ctx := context.Background()

	_, filename, _, err := svc.ExportCSV(ctx, "user-1", domain.TransactionFilter{})
	if err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if filename != "transactions.csv" {
		t.Fatalf("filename = %q", filename)
	}

	_, filename, _, err = svc.ExportCSV(ctx, "user-1", domain.TransactionFilter{
		From: domain.MustParseDate("2026-03-01"),
	})
	if err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if filename != "transactions_from_2026-03-01.csv" {
		t.Fatalf("filename = %q", filename)
	}
}

func TestParseCSVAmountFormats(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	csvData := strings.Join([]string{
		"date,category,amount",
		"2026-03-01,A,\"1 250,75\"",
		"2026-03-01,B,\"1 250.75\"",
		"2026-03-01,C,-99.90",
		"2026-03-01,D,\"100 ₽\"",
	}, "\n")

	report, err := svc.ImportCSV(context.Background(), "user-1", []byte(csvData), false)
	if err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	if report.Imported != 4 {
		t.Fatalf("report = %+v", report)
	}
	want := map[string]int64{"A": 125075, "B": 125075, "C": 9990, "D": 10000}
	for _, item := range txRepo.items {
		if item.AmountMinor != want[item.Category] {
			t.Fatalf("%s: amount = %d, want %d", item.Category, item.AmountMinor, want[item.Category])
		}
	}
	_ = time.Now
}

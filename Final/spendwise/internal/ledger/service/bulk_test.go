package service_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spendwise/spendwise/internal/ledger/domain"
	"github.com/spendwise/spendwise/internal/ledger/service"
)

func TestBulkCreateProcessesEveryItem(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, cache := newService(t, func(o *service.Options) { o.BulkWorkers = 4 })

	items := make([]service.TransactionInput, 0, 24)
	for i := 0; i < 24; i++ {
		items = append(items, service.TransactionInput{
			AmountMinor: int64(100 * (i + 1)),
			Category:    fmt.Sprintf("category-%d", i%3),
			OccurredAt:  "2026-03-10",
		})
	}

	summary, err := svc.BulkCreate(context.Background(), "user-1", items)
	if err != nil {
		t.Fatalf("BulkCreate: %v", err)
	}
	if summary.Total != 24 || summary.Accepted != 24 || summary.Rejected != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	if len(summary.Items) != 24 {
		t.Fatalf("items = %d", len(summary.Items))
	}
	for i, item := range summary.Items {
		if item.Index != i {
			t.Fatalf("item %d has index %d (order must be preserved)", i, item.Index)
		}
		if item.Status != domain.BulkStatusCreated {
			t.Fatalf("item %d status = %q", i, item.Status)
		}
		if item.Transaction == nil || item.Transaction.AmountMinor != int64(100*(i+1)) {
			t.Fatalf("item %d transaction = %+v", i, item.Transaction)
		}
	}
	if got := txRepo.count(); got != 24 {
		t.Fatalf("stored = %d, want 24", got)
	}
	if cache.invalidates != 1 {
		t.Fatalf("invalidations = %d, want exactly one per batch", cache.invalidates)
	}
}

func TestBulkCreateReportsBudgetRejections(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	txRepo.limits["Продукты"] = 10_000

	summary, err := svc.BulkCreate(context.Background(), "user-1", []service.TransactionInput{
		{AmountMinor: 4_000, Category: "Продукты", OccurredAt: "2026-03-01"},
		{AmountMinor: 3_000, Category: "Продукты", OccurredAt: "2026-03-02"},
		{AmountMinor: 5_000, Category: "Продукты", OccurredAt: "2026-03-03"},
	})
	if err != nil {
		t.Fatalf("BulkCreate: %v", err)
	}
	// 40.00 + 30.00 fit into the 100.00 limit, the third 50.00 does not.
	// Which item loses the race is not deterministic (the pool runs them
	// concurrently), so only the totals and the rejection reason are asserted.
	if summary.Accepted != 2 || summary.Rejected != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	rejected := make([]domain.BulkItemResult, 0, 1)
	for _, item := range summary.Items {
		if item.Status == domain.BulkStatusRejected {
			rejected = append(rejected, item)
		}
	}
	if len(rejected) != 1 {
		t.Fatalf("rejected items = %d, want 1", len(rejected))
	}
	if rejected[0].Code != domain.CodeBudgetExceeded {
		t.Fatalf("rejected code = %q, want %q", rejected[0].Code, domain.CodeBudgetExceeded)
	}
	if rejected[0].Message == "" {
		t.Fatal("a rejected item must carry a message")
	}
	if got := txRepo.count(); got != 2 {
		t.Fatalf("stored = %d, want 2", got)
	}
}

func TestBulkCreateWithCanceledContext(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	summary, err := svc.BulkCreate(ctx, "user-1", []service.TransactionInput{
		{AmountMinor: 100, Category: "Кафе", OccurredAt: "2026-03-01"},
		{AmountMinor: 200, Category: "Кафе", OccurredAt: "2026-03-02"},
		{AmountMinor: 300, Category: "Кафе", OccurredAt: "2026-03-03"},
	})
	if err != nil {
		t.Fatalf("BulkCreate must return a summary, not an error: %v", err)
	}
	if summary.Accepted != 0 || summary.Rejected != 3 {
		t.Fatalf("summary = %+v", summary)
	}
	for _, item := range summary.Items {
		if item.Code != domain.CodeCanceled {
			t.Fatalf("item %d code = %q, want canceled", item.Index, item.Code)
		}
	}
	if got := txRepo.count(); got != 0 {
		t.Fatalf("stored = %d, want 0", got)
	}
}

func TestBulkCreateCancellationDuringWork(t *testing.T) {
	t.Parallel()

	svc, txRepo, _, _ := newService(t, func(o *service.Options) { o.BulkWorkers = 2 })
	txRepo.delay = 5 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Millisecond)
	defer cancel()

	items := make([]service.TransactionInput, 0, 40)
	for i := 0; i < 40; i++ {
		items = append(items, service.TransactionInput{AmountMinor: 100, Category: "Кафе", OccurredAt: "2026-03-01"})
	}

	summary, err := svc.BulkCreate(ctx, "user-1", items)
	if err != nil {
		t.Fatalf("BulkCreate: %v", err)
	}
	if summary.Total != 40 {
		t.Fatalf("total = %d", summary.Total)
	}
	if summary.Accepted+summary.Rejected != 40 {
		t.Fatalf("accepted+rejected = %d+%d", summary.Accepted, summary.Rejected)
	}
	if summary.Accepted >= 40 {
		t.Fatal("the timeout must cancel at least some items")
	}
	if got := txRepo.count(); got != summary.Accepted {
		t.Fatalf("stored = %d, accepted = %d", got, summary.Accepted)
	}
}

func TestBulkCreateLimits(t *testing.T) {
	t.Parallel()

	svc, _, _, _ := newService(t, func(o *service.Options) { o.BulkMaxItems = 2 })

	if _, err := svc.BulkCreate(context.Background(), "user-1", nil); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("empty batch: error = %v", err)
	}
	tooMany := []service.TransactionInput{
		{AmountMinor: 1, Category: "Кафе"},
		{AmountMinor: 2, Category: "Кафе"},
		{AmountMinor: 3, Category: "Кафе"},
	}
	if _, err := svc.BulkCreate(context.Background(), "user-1", tooMany); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("too many items: error = %v", err)
	}
}

func TestBulkCreateIsRaceFree(t *testing.T) {
	svc, txRepo, _, _ := newService(t, func(o *service.Options) { o.BulkWorkers = 8 })

	const total = 200
	items := make([]service.TransactionInput, 0, total)
	for i := 0; i < total; i++ {
		items = append(items, service.TransactionInput{
			AmountMinor: int64(i + 1),
			Category:    fmt.Sprintf("cat-%d", i%5),
			OccurredAt:  "2026-03-10",
		})
	}

	var accepted int64
	summary, err := svc.BulkCreate(context.Background(), "user-1", items)
	if err != nil {
		t.Fatalf("BulkCreate: %v", err)
	}
	for _, item := range summary.Items {
		if item.Status == domain.BulkStatusCreated {
			atomic.AddInt64(&accepted, 1)
		}
	}
	if accepted != total {
		t.Fatalf("accepted = %d, want %d", accepted, total)
	}
	if got := txRepo.count(); got != total {
		t.Fatalf("stored = %d", got)
	}
}

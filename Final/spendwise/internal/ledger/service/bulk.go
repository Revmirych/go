package service

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

// BulkCreate stores many transactions concurrently with a worker pool.
//
// The pool is bounded by BULK_WORKERS, results keep the request order and the
// whole batch is cancellable: when the caller's context is cancelled every
// queued item is reported as "canceled" instead of being written. Results are
// written into pre-allocated slots (one writer per index), so the function is
// race-free and passes "go test -race".
func (s *Service) BulkCreate(ctx context.Context, userID string, inputs []TransactionInput) (domain.BulkSummary, error) {
	if err := requireUser(userID); err != nil {
		return domain.BulkSummary{}, err
	}
	if len(inputs) == 0 {
		return domain.BulkSummary{}, domain.Validationf("items", "must not be empty")
	}
	if len(inputs) > s.bulkMaxItems {
		return domain.BulkSummary{}, domain.Validationf("items", "must not contain more than %d items", s.bulkMaxItems)
	}

	workers := s.bulkWorkers
	if workers > len(inputs) {
		workers = len(inputs)
	}

	results := make([]domain.BulkItemResult, len(inputs))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				results[idx] = s.processBulkItem(ctx, userID, idx, inputs[idx])
			}
		}()
	}

feed:
	for idx := range inputs {
		select {
		case <-ctx.Done():
			for rest := idx; rest < len(inputs); rest++ {
				results[rest] = canceledItem(rest, ctx.Err())
			}
			break feed
		case jobs <- idx:
		}
	}
	close(jobs)
	wg.Wait()

	summary := domain.BulkSummary{Total: len(inputs), Items: results}
	for _, item := range results {
		switch item.Status {
		case domain.BulkStatusCreated:
			summary.Accepted++
		default:
			summary.Rejected++
		}
	}

	s.invalidateCache(ctx, userID)
	s.log.Info("bulk transactions processed",
		slog.String("user_id", userID),
		slog.Int("total", summary.Total),
		slog.Int("accepted", summary.Accepted),
		slog.Int("rejected", summary.Rejected),
		slog.Int("workers", workers),
	)
	return summary, nil
}

func (s *Service) processBulkItem(ctx context.Context, userID string, index int, in TransactionInput) domain.BulkItemResult {
	if err := ctx.Err(); err != nil {
		return canceledItem(index, err)
	}

	t, status, err := s.createTransaction(ctx, userID, in)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return canceledItem(index, err)
		}
		return domain.BulkItemResult{
			Index:   index,
			Status:  domain.BulkStatusRejected,
			Code:    domain.ErrorCode(err),
			Message: domain.PublicMessage(err),
		}
	}
	return domain.BulkItemResult{
		Index:        index,
		Status:       domain.BulkStatusCreated,
		Transaction:  &t,
		BudgetStatus: status,
	}
}

func canceledItem(index int, err error) domain.BulkItemResult {
	msg := "operation canceled"
	if err != nil {
		msg = err.Error()
	}
	return domain.BulkItemResult{
		Index:   index,
		Status:  domain.BulkStatusRejected,
		Code:    domain.CodeCanceled,
		Message: msg,
	}
}

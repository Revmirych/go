package service_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

// fakeTransactionRepo is an in-memory domain.TransactionRepository. It applies
// the very same budget check contract as the PostgreSQL implementation: the
// check callback runs before anything is stored.
type fakeTransactionRepo struct {
	mu       sync.Mutex
	items    []domain.Transaction
	limits   map[string]int64
	spent    map[string]int64
	createFn func(ctx context.Context, t domain.Transaction) (domain.Transaction, error)
	delay    time.Duration
}

func newFakeTransactionRepo() *fakeTransactionRepo {
	return &fakeTransactionRepo{
		limits: make(map[string]int64),
		spent:  make(map[string]int64),
	}
}

func (r *fakeTransactionRepo) Create(_ context.Context, t domain.Transaction) (domain.Transaction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.store(t), nil
}

func (r *fakeTransactionRepo) CreateWithBudgetCheck(ctx context.Context, t domain.Transaction, check domain.BudgetCheck) (domain.Transaction, error) {
	if r.delay > 0 {
		select {
		case <-time.After(r.delay):
		case <-ctx.Done():
			return domain.Transaction{}, ctx.Err()
		}
	}
	if r.createFn != nil {
		return r.createFn(ctx, t)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	limit := r.limits[t.Category]
	spent := r.spent[t.Category]
	if t.Kind == domain.KindIncome {
		limit = 0
	}
	if check != nil {
		if err := check(limit, spent); err != nil {
			return domain.Transaction{}, err
		}
	}
	if t.Kind == domain.KindExpense {
		r.spent[t.Category] = spent + t.AmountMinor
	}
	return r.store(t), nil
}

func (r *fakeTransactionRepo) store(t domain.Transaction) domain.Transaction {
	t.ID = fmt.Sprintf("tx-%d", len(r.items)+1)
	t.CreatedAt = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	r.items = append(r.items, t)
	return t
}

func (r *fakeTransactionRepo) List(_ context.Context, f domain.TransactionFilter) ([]domain.Transaction, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	limit, offset, err := domain.NormalizePage(f.Limit, f.Offset)
	if err != nil {
		return nil, 0, err
	}

	matched := make([]domain.Transaction, 0, len(r.items))
	for i := len(r.items) - 1; i >= 0; i-- {
		item := r.items[i]
		if f.Category != "" && item.Category != f.Category {
			continue
		}
		if f.Kind != "" && item.Kind != f.Kind {
			continue
		}
		if !f.From.IsZero() && item.OccurredAt.Before(f.From) {
			continue
		}
		if !f.To.IsZero() && item.OccurredAt.After(f.To) {
			continue
		}
		matched = append(matched, item)
	}

	total := len(matched)
	if offset >= total {
		return []domain.Transaction{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return matched[offset:end], total, nil
}

func (r *fakeTransactionRepo) Export(_ context.Context, f domain.TransactionFilter) ([]domain.Transaction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]domain.Transaction, 0, len(r.items))
	for _, item := range r.items {
		if f.Category != "" && item.Category != f.Category {
			continue
		}
		if f.Kind != "" && item.Kind != f.Kind {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

func (r *fakeTransactionRepo) SpendingByCategory(_ context.Context, _ string, _, _ time.Time) ([]domain.SpendingByCategory, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]domain.SpendingByCategory, 0, len(r.spent))
	for category, spent := range r.spent {
		count := 0
		for _, item := range r.items {
			if item.Category == category && item.Kind == domain.KindExpense {
				count++
			}
		}
		out = append(out, domain.SpendingByCategory{Category: category, Spent: spent, Count: count})
	}
	return out, nil
}

func (r *fakeTransactionRepo) Totals(_ context.Context, _ string, _, _ time.Time) (domain.Totals, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var totals domain.Totals
	for _, item := range r.items {
		totals.Count++
		switch item.Kind {
		case domain.KindExpense:
			totals.SpentMinor += item.AmountMinor
		case domain.KindIncome:
			totals.IncomeMinor += item.AmountMinor
		}
	}
	return totals, nil
}

func (r *fakeTransactionRepo) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.items)
}

// fakeBudgetRepo is an in-memory domain.BudgetRepository.
type fakeBudgetRepo struct {
	mu      sync.Mutex
	items   map[string]domain.Budget
	deletes int
}

func newFakeBudgetRepo() *fakeBudgetRepo {
	return &fakeBudgetRepo{items: make(map[string]domain.Budget)}
}

func budgetKey(category string, period time.Time) string {
	return category + "|" + domain.FormatPeriod(period)
}

func (r *fakeBudgetRepo) Upsert(_ context.Context, b domain.Budget) (domain.Budget, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := budgetKey(b.Category, b.Period)
	_, exists := r.items[key]
	b.ID = "budget-1"
	b.CreatedAt = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	b.UpdatedAt = b.CreatedAt
	if seen, ok := r.items[key]; ok {
		b.CreatedAt = seen.CreatedAt
	}
	r.items[key] = b
	return b, !exists, nil
}

func (r *fakeBudgetRepo) List(_ context.Context, _ string, period time.Time) ([]domain.Budget, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]domain.Budget, 0, len(r.items))
	for _, item := range r.items {
		if domain.FormatPeriod(item.Period) == domain.FormatPeriod(period) {
			out = append(out, item)
		}
	}
	return out, nil
}

func (r *fakeBudgetRepo) ListRange(_ context.Context, _ string, from, to time.Time) ([]domain.Budget, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]domain.Budget, 0, len(r.items))
	for _, item := range r.items {
		if !item.Period.Before(domain.MonthStart(from)) && !item.Period.After(domain.MonthStart(to)) {
			out = append(out, item)
		}
	}
	return out, nil
}

func (r *fakeBudgetRepo) Delete(_ context.Context, _, category string, period time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := budgetKey(category, period)
	if _, ok := r.items[key]; !ok {
		return fmt.Errorf("%w: budget does not exist", domain.ErrNotFound)
	}
	delete(r.items, key)
	r.deletes++
	return nil
}

// fakeCache is an in-memory domain.ReportCache.
type fakeCache struct {
	mu          sync.Mutex
	data        map[string]domain.Summary
	hits        int
	misses      int
	sets        int
	invalidates int
	failGet     bool
}

func newFakeCache() *fakeCache { return &fakeCache{data: make(map[string]domain.Summary)} }

func cacheKey(userID string, from, to time.Time) string {
	return userID + "|" + domain.FormatDate(from) + "|" + domain.FormatDate(to)
}

func (c *fakeCache) Get(_ context.Context, userID string, from, to time.Time) (domain.Summary, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.failGet {
		return domain.Summary{}, false, errors.New("redis is down")
	}
	value, ok := c.data[cacheKey(userID, from, to)]
	if !ok {
		c.misses++
		return domain.Summary{}, false, nil
	}
	c.hits++
	return value, true, nil
}

func (c *fakeCache) Set(_ context.Context, userID string, from, to time.Time, s domain.Summary) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.sets++
	c.data[cacheKey(userID, from, to)] = s
	return nil
}

func (c *fakeCache) Invalidate(_ context.Context, userID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.invalidates++
	for key := range c.data {
		if len(key) > len(userID) && key[:len(userID)] == userID {
			delete(c.data, key)
		}
	}
	return nil
}

// fakeClock is a frozen domain.Clock.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }
func (c *fakeClock) advance(d time.Duration) {
	c.now = c.now.Add(d)
}

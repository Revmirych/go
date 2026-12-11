// Package service contains the use cases of the ledger: budgets,
// transactions, the budget rule, CSV import/export, bulk writes and reports.
//
// The service depends only on domain interfaces, so it can be tested with
// in-memory fakes (see service_test.go) and knows nothing about gRPC, SQL or
// Redis.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/spendwise/spendwise/internal/ledger/domain"
)

// Options are the dependencies of the service.
type Options struct {
	Transactions domain.TransactionRepository
	Budgets      domain.BudgetRepository
	Cache        domain.ReportCache
	Clock        domain.Clock
	Logger       *slog.Logger
	CacheTTL     time.Duration
	BulkWorkers  int
	BulkMaxItems int
	CSVMaxBytes  int64
}

// Service implements the ledger use cases.
type Service struct {
	tx           domain.TransactionRepository
	budgets      domain.BudgetRepository
	cache        domain.ReportCache
	clock        domain.Clock
	log          *slog.Logger
	cacheTTL     time.Duration
	bulkWorkers  int
	bulkMaxItems int
	csvMaxBytes  int64
}

// MaxCSVRows bounds a single CSV import.
const MaxCSVRows = 5000

// New validates the options and builds the service.
func New(o Options) (*Service, error) {
	switch {
	case o.Transactions == nil:
		return nil, errors.New("ledger service: transaction repository is required")
	case o.Budgets == nil:
		return nil, errors.New("ledger service: budget repository is required")
	case o.Clock == nil:
		return nil, errors.New("ledger service: clock is required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.BulkWorkers <= 0 {
		o.BulkWorkers = 4
	}
	if o.BulkMaxItems <= 0 {
		o.BulkMaxItems = 500
	}
	if o.CSVMaxBytes <= 0 {
		o.CSVMaxBytes = 5 << 20
	}
	return &Service{
		tx:           o.Transactions,
		budgets:      o.Budgets,
		cache:        o.Cache,
		clock:        o.Clock,
		log:          o.Logger,
		cacheTTL:     o.CacheTTL,
		bulkWorkers:  o.BulkWorkers,
		bulkMaxItems: o.BulkMaxItems,
		csvMaxBytes:  o.CSVMaxBytes,
	}, nil
}

// BudgetInput is the transport-neutral input of a budget upsert.
type BudgetInput struct {
	Category   string
	Period     string
	LimitMinor int64
	Currency   string
}

// TransactionInput is the transport-neutral input of a transaction.
type TransactionInput struct {
	Kind        string
	AmountMinor int64
	Currency    string
	Category    string
	Description string
	OccurredAt  string
	Source      string
}

// CreateBudget validates and upserts a budget. The boolean reports whether a
// new budget was created (true) or an existing one was updated (false).
func (s *Service) CreateBudget(ctx context.Context, userID string, in BudgetInput) (domain.Budget, bool, error) {
	if err := requireUser(userID); err != nil {
		return domain.Budget{}, false, err
	}
	period, err := s.resolvePeriod(in.Period)
	if err != nil {
		return domain.Budget{}, false, err
	}

	budget, err := domain.NewBudget(domain.NewBudgetParams{
		Category:   in.Category,
		Period:     period,
		LimitMinor: in.LimitMinor,
		Currency:   in.Currency,
	})
	if err != nil {
		return domain.Budget{}, false, err
	}
	budget.UserID = userID

	stored, created, err := s.budgets.Upsert(ctx, budget)
	if err != nil {
		return domain.Budget{}, false, err
	}
	s.invalidateCache(ctx, userID)

	s.log.Info("budget upserted",
		slog.String("user_id", userID),
		slog.String("category", stored.Category),
		slog.String("period", domain.FormatPeriod(stored.Period)),
		slog.Int64("limit_minor", stored.LimitMinor),
		slog.Bool("created", created),
	)
	return stored, created, nil
}

// ListBudgets returns the budgets of a month (the current month by default).
func (s *Service) ListBudgets(ctx context.Context, userID, periodRaw string) ([]domain.Budget, error) {
	if err := requireUser(userID); err != nil {
		return nil, err
	}
	period, err := s.resolvePeriod(periodRaw)
	if err != nil {
		return nil, err
	}
	return s.budgets.List(ctx, userID, period)
}

// DeleteBudget removes the budget of a category/month.
func (s *Service) DeleteBudget(ctx context.Context, userID, category, periodRaw string) error {
	if err := requireUser(userID); err != nil {
		return err
	}
	if strings.TrimSpace(category) == "" {
		return domain.Validationf("category", "is required")
	}
	period, err := s.resolvePeriod(periodRaw)
	if err != nil {
		return err
	}
	if err := s.budgets.Delete(ctx, userID, strings.TrimSpace(category), period); err != nil {
		return err
	}
	s.invalidateCache(ctx, userID)
	s.log.Info("budget deleted",
		slog.String("user_id", userID),
		slog.String("category", category),
		slog.String("period", domain.FormatPeriod(period)),
	)
	return nil
}

// CreateTransaction validates a transaction, applies the budget rule and
// stores it. A budget overflow is returned as *domain.BudgetExceededError and
// nothing is written.
func (s *Service) CreateTransaction(ctx context.Context, userID string, in TransactionInput) (domain.Transaction, domain.BudgetStatus, error) {
	stored, status, err := s.createTransaction(ctx, userID, in)
	if err != nil {
		return domain.Transaction{}, domain.BudgetStatus{}, err
	}
	s.invalidateCache(ctx, userID)
	return stored, status, nil
}

// createTransaction is the write path without cache invalidation, so that bulk
// and CSV imports can invalidate once for the whole batch.
func (s *Service) createTransaction(ctx context.Context, userID string, in TransactionInput) (domain.Transaction, domain.BudgetStatus, error) {
	if err := requireUser(userID); err != nil {
		return domain.Transaction{}, domain.BudgetStatus{}, err
	}
	t, err := s.buildTransaction(userID, in)
	if err != nil {
		return domain.Transaction{}, domain.BudgetStatus{}, err
	}

	var status domain.BudgetStatus
	stored, err := s.tx.CreateWithBudgetCheck(ctx, t, s.budgetCheck(t, &status))
	if err != nil {
		return domain.Transaction{}, domain.BudgetStatus{}, err
	}

	s.log.Info("transaction created",
		slog.String("user_id", userID),
		slog.String("transaction_id", stored.ID),
		slog.String("category", stored.Category),
		slog.Int64("amount_minor", stored.AmountMinor),
		slog.Bool("has_budget", status.HasBudget),
	)
	return stored, status, nil
}

// ListTransactions returns a page of transactions.
func (s *Service) ListTransactions(ctx context.Context, userID string, f domain.TransactionFilter) ([]domain.Transaction, int, error) {
	if err := requireUser(userID); err != nil {
		return nil, 0, err
	}
	f.UserID = userID
	if err := f.Validate(); err != nil {
		return nil, 0, err
	}
	return s.tx.List(ctx, f)
}

// Summary returns the report of a period, served from Redis when possible.
// The boolean reports whether the summary came from the cache.
func (s *Service) Summary(ctx context.Context, userID, fromRaw, toRaw string, refresh bool) (domain.Summary, bool, error) {
	if err := requireUser(userID); err != nil {
		return domain.Summary{}, false, err
	}
	from, err := domain.ParseDate(fromRaw)
	if err != nil {
		return domain.Summary{}, false, err
	}
	to, err := domain.ParseDate(toRaw)
	if err != nil {
		return domain.Summary{}, false, err
	}
	if err := domain.ValidateRange(from, to); err != nil {
		return domain.Summary{}, false, err
	}

	if !refresh {
		if cached, ok, cerr := s.cache.Get(ctx, userID, from, to); cerr != nil {
			s.log.Warn("report cache read failed, recomputing",
				slog.String("user_id", userID),
				slog.String("error", cerr.Error()),
			)
		} else if ok {
			s.log.Info("report cache hit",
				slog.String("user_id", userID),
				slog.String("from", domain.FormatDate(from)),
				slog.String("to", domain.FormatDate(to)),
			)
			return cached, true, nil
		}
	}
	s.log.Info("report cache miss",
		slog.String("user_id", userID),
		slog.String("from", domain.FormatDate(from)),
		slog.String("to", domain.FormatDate(to)),
		slog.Bool("forced_refresh", refresh),
	)

	spending, err := s.tx.SpendingByCategory(ctx, userID, from, to)
	if err != nil {
		return domain.Summary{}, false, err
	}
	totals, err := s.tx.Totals(ctx, userID, from, to)
	if err != nil {
		return domain.Summary{}, false, err
	}
	budgets, err := s.budgets.ListRange(ctx, userID, from, to)
	if err != nil {
		return domain.Summary{}, false, err
	}

	summary := domain.BuildSummary(from, to, spending, budgets, totals, s.clock.Now())
	if err := s.cache.Set(ctx, userID, from, to, summary); err != nil {
		s.log.Warn("report cache write failed", slog.String("error", err.Error()))
	} else {
		s.log.Info("report cached",
			slog.String("user_id", userID),
			slog.Int64("ttl_seconds", int64(s.cacheTTL.Seconds())),
		)
	}
	return summary, false, nil
}

func (s *Service) budgetCheck(t domain.Transaction, status *domain.BudgetStatus) domain.BudgetCheck {
	return func(limitMinor, spentMinor int64) error {
		if t.Kind != domain.KindExpense {
			*status = domain.BudgetStatus{}
			return nil
		}
		if err := domain.EnsureWithinBudgetFor(t.Category, t.AmountMinor, limitMinor, spentMinor); err != nil {
			return err
		}
		*status = domain.NewBudgetStatus(limitMinor, spentMinor, t.AmountMinor)
		return nil
	}
}

func (s *Service) buildTransaction(userID string, in TransactionInput) (domain.Transaction, error) {
	occurred, err := s.resolveDate(in.OccurredAt)
	if err != nil {
		return domain.Transaction{}, err
	}
	t, err := domain.NewTransaction(domain.NewTransactionParams{
		Kind:        in.Kind,
		AmountMinor: in.AmountMinor,
		Currency:    in.Currency,
		Category:    in.Category,
		Description: in.Description,
		OccurredAt:  occurred,
		Source:      in.Source,
	})
	if err != nil {
		return domain.Transaction{}, err
	}
	t.UserID = userID
	return t, nil
}

func (s *Service) resolveDate(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return s.clock.Now().UTC().Truncate(24 * time.Hour), nil
	}
	return domain.ParseDate(raw)
}

func (s *Service) resolvePeriod(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return domain.MonthStart(s.clock.Now()), nil
	}
	return domain.ParsePeriod(raw)
}

func (s *Service) invalidateCache(ctx context.Context, userID string) {
	if s.cache == nil {
		return
	}
	// The write already succeeded: invalidate with a detached, bounded context
	// so that a client disconnect cannot leave a stale report behind.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()

	if err := s.cache.Invalidate(ctx, userID); err != nil {
		s.log.Warn("report cache invalidation failed",
			slog.String("user_id", userID),
			slog.String("error", err.Error()),
		)
	}
}

func requireUser(userID string) error {
	if strings.TrimSpace(userID) == "" {
		return fmt.Errorf("%w: authenticated user is missing", domain.ErrUnauthorized)
	}
	return nil
}

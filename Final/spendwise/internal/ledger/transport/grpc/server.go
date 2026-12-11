// Package grpcserver exposes the ledger use cases over gRPC.
package grpcserver

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
	"github.com/spendwise/spendwise/internal/ledger/domain"
	"github.com/spendwise/spendwise/internal/ledger/service"
	"github.com/spendwise/spendwise/internal/platform/authn"
	"github.com/spendwise/spendwise/internal/platform/grpcerr"
)

// Server implements ledgerv1.LedgerServiceServer.
type Server struct {
	ledgerv1.UnimplementedLedgerServiceServer

	service *service.Service
	version string
}

// New builds the gRPC server.
func New(svc *service.Service, version string) *Server {
	return &Server{service: svc, version: version}
}

// Ping is the dependency-free liveness probe.
func (s *Server) Ping(context.Context, *ledgerv1.PingRequest) (*ledgerv1.PingResponse, error) {
	return &ledgerv1.PingResponse{
		Status:     "ok",
		Service:    "ledger",
		Version:    s.version,
		ServerTime: timestamppb.Now(),
	}, nil
}

// CreateBudget upserts a monthly budget.
func (s *Server) CreateBudget(ctx context.Context, req *ledgerv1.CreateBudgetRequest) (*ledgerv1.CreateBudgetResponse, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}

	budget, created, err := s.service.CreateBudget(ctx, userID, service.BudgetInput{
		Category:   req.GetCategory(),
		Period:     req.GetPeriod(),
		LimitMinor: req.GetLimitMinor(),
		Currency:   req.GetCurrency(),
	})
	if err != nil {
		return nil, toStatus(err)
	}
	return &ledgerv1.CreateBudgetResponse{Budget: budgetToProto(budget), Created: created}, nil
}

// ListBudgets returns the budgets of a month.
func (s *Server) ListBudgets(ctx context.Context, req *ledgerv1.ListBudgetsRequest) (*ledgerv1.ListBudgetsResponse, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}

	budgets, err := s.service.ListBudgets(ctx, userID, req.GetPeriod())
	if err != nil {
		return nil, toStatus(err)
	}
	items := make([]*ledgerv1.Budget, 0, len(budgets))
	for _, b := range budgets {
		items = append(items, budgetToProto(b))
	}
	return &ledgerv1.ListBudgetsResponse{Items: items}, nil
}

// DeleteBudget removes the budget of a category/month.
func (s *Server) DeleteBudget(ctx context.Context, req *ledgerv1.DeleteBudgetRequest) (*ledgerv1.DeleteBudgetResponse, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}

	if err := s.service.DeleteBudget(ctx, userID, req.GetCategory(), req.GetPeriod()); err != nil {
		return nil, toStatus(err)
	}
	return &ledgerv1.DeleteBudgetResponse{Deleted: true}, nil
}

// CreateTransaction stores one transaction after the budget rule check.
func (s *Server) CreateTransaction(ctx context.Context, req *ledgerv1.CreateTransactionRequest) (*ledgerv1.CreateTransactionResponse, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}

	t, budgetStatus, err := s.service.CreateTransaction(ctx, userID, backlogInput(req.GetKind(), req.GetAmountMinor(),
		req.GetCurrency(), req.GetCategory(), req.GetDescription(), req.GetOccurredAt(), req.GetSource()))
	if err != nil {
		return nil, toStatus(err)
	}
	return &ledgerv1.CreateTransactionResponse{
		Transaction:  transactionToProto(t),
		BudgetStatus: budgetStatusToProto(budgetStatus),
	}, nil
}

// BulkCreateTransactions stores many transactions concurrently.
func (s *Server) BulkCreateTransactions(ctx context.Context, req *ledgerv1.BulkCreateTransactionsRequest) (*ledgerv1.BulkCreateTransactionsResponse, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}

	inputs := make([]service.TransactionInput, 0, len(req.GetItems()))
	for _, item := range req.GetItems() {
		inputs = append(inputs, backlogInput(item.GetKind(), item.GetAmountMinor(), item.GetCurrency(),
			item.GetCategory(), item.GetDescription(), item.GetOccurredAt(), ""))
	}

	summary, err := s.service.BulkCreate(ctx, userID, inputs)
	if err != nil {
		return nil, toStatus(err)
	}

	items := make([]*ledgerv1.BulkItemResult, 0, len(summary.Items))
	for _, item := range summary.Items {
		proto := &ledgerv1.BulkItemResult{
			Index:        int32(item.Index),
			Status:       item.Status,
			BudgetStatus: budgetStatusToProto(item.BudgetStatus),
			ErrorCode:    item.Code,
			ErrorMessage: item.Message,
		}
		if item.Transaction != nil {
			proto.Transaction = transactionToProto(*item.Transaction)
		}
		items = append(items, proto)
	}

	return &ledgerv1.BulkCreateTransactionsResponse{
		Total:    int32(summary.Total),
		Accepted: int32(summary.Accepted),
		Rejected: int32(summary.Rejected),
		Items:    items,
	}, nil
}

// ListTransactions returns a page of transactions.
func (s *Server) ListTransactions(ctx context.Context, req *ledgerv1.ListTransactionsRequest) (*ledgerv1.ListTransactionsResponse, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}

	limit, offset, err := domain.NormalizePage(int(req.GetLimit()), int(req.GetOffset()))
	if err != nil {
		return nil, toStatus(err)
	}

	filter := domain.TransactionFilter{
		UserID:   userID,
		Category: req.GetCategory(),
		Kind:     domain.Kind(req.GetKind()),
		Limit:    limit,
		Offset:   offset,
	}
	if req.GetFromDate() != "" {
		if filter.From, err = domain.ParseDate(req.GetFromDate()); err != nil {
			return nil, toStatus(err)
		}
	}
	if req.GetToDate() != "" {
		if filter.To, err = domain.ParseDate(req.GetToDate()); err != nil {
			return nil, toStatus(err)
		}
	}

	items, total, err := s.service.ListTransactions(ctx, userID, filter)
	if err != nil {
		return nil, toStatus(err)
	}

	out := make([]*ledgerv1.Transaction, 0, len(items))
	for _, t := range items {
		out = append(out, transactionToProto(t))
	}
	return &ledgerv1.ListTransactionsResponse{
		Items:  out,
		Total:  int32(total),
		Limit:  int32(limit),
		Offset: int32(offset),
	}, nil
}

// ImportTransactionsCSV imports a CSV document.
func (s *Server) ImportTransactionsCSV(ctx context.Context, req *ledgerv1.ImportTransactionsCSVRequest) (*ledgerv1.ImportTransactionsCSVResponse, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}

	report, err := s.service.ImportCSV(ctx, userID, req.GetCsvData(), req.GetDryRun())
	if err != nil {
		return nil, toStatus(err)
	}

	importErrors := make([]*ledgerv1.ImportError, 0, len(report.Errors))
	for _, e := range report.Errors {
		importErrors = append(importErrors, &ledgerv1.ImportError{
			Line:    int32(e.Line),
			Message: e.Message,
			Raw:     e.Raw,
		})
	}
	return &ledgerv1.ImportTransactionsCSVResponse{
		Total:    int32(report.Total),
		Imported: int32(report.Imported),
		Failed:   int32(report.Failed),
		Errors:   importErrors,
		DryRun:   report.DryRun,
	}, nil
}

// ExportTransactionsCSV renders transactions as CSV.
func (s *Server) ExportTransactionsCSV(ctx context.Context, req *ledgerv1.ExportTransactionsCSVRequest) (*ledgerv1.ExportTransactionsCSVResponse, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}

	filter := domain.TransactionFilter{
		UserID:   userID,
		Category: req.GetCategory(),
		Kind:     domain.Kind(req.GetKind()),
	}
	if req.GetFromDate() != "" {
		if filter.From, err = domain.ParseDate(req.GetFromDate()); err != nil {
			return nil, toStatus(err)
		}
	}
	if req.GetToDate() != "" {
		if filter.To, err = domain.ParseDate(req.GetToDate()); err != nil {
			return nil, toStatus(err)
		}
	}

	data, filename, rows, err := s.service.ExportCSV(ctx, userID, filter)
	if err != nil {
		return nil, toStatus(err)
	}
	return &ledgerv1.ExportTransactionsCSVResponse{
		CsvData:  data,
		Filename: filename,
		Rows:     int32(rows),
	}, nil
}

// GetSummary returns the report of a period (served from Redis when possible).
func (s *Server) GetSummary(ctx context.Context, req *ledgerv1.GetSummaryRequest) (*ledgerv1.GetSummaryResponse, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}

	summary, cached, err := s.service.Summary(ctx, userID, req.GetFromDate(), req.GetToDate(), req.GetRefresh())
	if err != nil {
		return nil, toStatus(err)
	}
	return &ledgerv1.GetSummaryResponse{Summary: summaryToProto(summary), Cached: cached}, nil
}

func currentUser(ctx context.Context) (string, error) {
	userID, ok := authn.UserIDFromContext(ctx)
	if !ok || userID == "" {
		return "", grpcerr.Error(grpcerr.KindUnauthenticated, "unauthorized", "authenticated user is missing", nil)
	}
	return userID, nil
}

func backlogInput(kind string, amountMinor int64, currency, category, description, occurredAt, source string) service.TransactionInput {
	return service.TransactionInput{
		Kind:        kind,
		AmountMinor: amountMinor,
		Currency:    currency,
		Category:    category,
		Description: description,
		OccurredAt:  occurredAt,
		Source:      source,
	}
}

func budgetToProto(b domain.Budget) *ledgerv1.Budget {
	return &ledgerv1.Budget{
		Id:           b.ID,
		Category:     b.Category,
		Period:       domain.FormatPeriod(b.Period),
		LimitMinor:   b.LimitMinor,
		Currency:     b.Currency,
		SpentMinor:   b.SpentMinor,
		UsagePercent: b.UsagePercent(),
		CreatedAt:    timestamp(b.CreatedAt),
		UpdatedAt:    timestamp(b.UpdatedAt),
	}
}

func transactionToProto(t domain.Transaction) *ledgerv1.Transaction {
	return &ledgerv1.Transaction{
		Id:          t.ID,
		Kind:        string(t.Kind),
		AmountMinor: t.AmountMinor,
		Currency:    t.Currency,
		Category:    t.Category,
		Description: t.Description,
		OccurredAt:  domain.FormatDate(t.OccurredAt),
		Source:      string(t.Source),
		CreatedAt:   timestamp(t.CreatedAt),
	}
}

func budgetStatusToProto(s domain.BudgetStatus) *ledgerv1.BudgetStatus {
	return &ledgerv1.BudgetStatus{
		HasBudget:    s.HasBudget,
		LimitMinor:   s.LimitMinor,
		SpentMinor:   s.SpentMinor,
		UsagePercent: s.UsagePercent,
		Exceeded:     s.Exceeded,
	}
}

func summaryToProto(s domain.Summary) *ledgerv1.Summary {
	categories := make([]*ledgerv1.CategoryReport, 0, len(s.Categories))
	for _, c := range s.Categories {
		categories = append(categories, &ledgerv1.CategoryReport{
			Category:          c.Category,
			SpentMinor:        c.SpentMinor,
			LimitMinor:        c.LimitMinor,
			RemainingMinor:    c.RemainingMinor,
			UsagePercent:      c.UsagePercent,
			Exceeded:          c.Exceeded,
			TransactionsCount: int32(c.TransactionsCount),
		})
	}
	return &ledgerv1.Summary{
		FromDate:           domain.FormatDate(s.From),
		ToDate:             domain.FormatDate(s.To),
		Currency:           s.Currency,
		TotalSpentMinor:    s.TotalSpentMinor,
		TotalIncomeMinor:   s.TotalIncomeMinor,
		NetMinor:           s.NetMinor,
		BudgetLimitMinor:   s.BudgetLimitMinor,
		BudgetSpentMinor:   s.BudgetSpentMinor,
		BudgetUsagePercent: s.BudgetUsage,
		Categories:         categories,
		GeneratedAt:        timestamp(s.GeneratedAt),
		TransactionsCount:  int32(s.TransactionsCount),
	}
}

func timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// toStatus maps domain errors to gRPC statuses with machine readable details.
func toStatus(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "request canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "deadline exceeded")
	}

	kind := grpcerr.KindInternal
	reason := domain.ErrorCode(err)
	metadata := map[string]string(nil)

	switch {
	case errors.Is(err, domain.ErrValidation):
		kind = grpcerr.KindValidation
	case errors.Is(err, domain.ErrNotFound):
		kind = grpcerr.KindNotFound
	case errors.Is(err, domain.ErrAlreadyExists):
		kind = grpcerr.KindAlreadyExists
	case errors.Is(err, domain.ErrUnauthorized):
		kind = grpcerr.KindUnauthenticated
		reason = "unauthorized"
	case errors.Is(err, domain.ErrBudgetExceeded):
		kind = grpcerr.KindConflict
		var be *domain.BudgetExceededError
		if errors.As(err, &be) {
			metadata = be.Details()
		}
	}

	if reason == "" {
		reason = "internal_error"
	}
	return grpcerr.Error(kind, reason, domain.PublicMessage(err), metadata)
}

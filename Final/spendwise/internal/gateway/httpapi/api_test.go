package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	authv1 "github.com/spendwise/spendwise/gen/go/auth/v1"
	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
	"github.com/spendwise/spendwise/internal/platform/jwt"
)

// fakeLedger implements ledgerv1.LedgerServiceClient with per-test functions.
type fakeLedger struct {
	ping              func(context.Context) (*ledgerv1.PingResponse, error)
	createBudget      func(context.Context, *ledgerv1.CreateBudgetRequest) (*ledgerv1.CreateBudgetResponse, error)
	listBudgets       func(context.Context, *ledgerv1.ListBudgetsRequest) (*ledgerv1.ListBudgetsResponse, error)
	deleteBudget      func(context.Context, *ledgerv1.DeleteBudgetRequest) (*ledgerv1.DeleteBudgetResponse, error)
	createTransaction func(context.Context, *ledgerv1.CreateTransactionRequest) (*ledgerv1.CreateTransactionResponse, error)
	bulkCreate        func(context.Context, *ledgerv1.BulkCreateTransactionsRequest) (*ledgerv1.BulkCreateTransactionsResponse, error)
	listTransactions  func(context.Context, *ledgerv1.ListTransactionsRequest) (*ledgerv1.ListTransactionsResponse, error)
	importCSV         func(context.Context, *ledgerv1.ImportTransactionsCSVRequest) (*ledgerv1.ImportTransactionsCSVResponse, error)
	exportCSV         func(context.Context, *ledgerv1.ExportTransactionsCSVRequest) (*ledgerv1.ExportTransactionsCSVResponse, error)
	getSummary        func(context.Context, *ledgerv1.GetSummaryRequest) (*ledgerv1.GetSummaryResponse, error)
}

func (f *fakeLedger) Ping(ctx context.Context, _ *ledgerv1.PingRequest, _ ...grpc.CallOption) (*ledgerv1.PingResponse, error) {
	if f.ping != nil {
		return f.ping(ctx)
	}
	return &ledgerv1.PingResponse{Status: "ok"}, nil
}

func (f *fakeLedger) CreateBudget(ctx context.Context, in *ledgerv1.CreateBudgetRequest, _ ...grpc.CallOption) (*ledgerv1.CreateBudgetResponse, error) {
	return f.createBudget(ctx, in)
}

func (f *fakeLedger) ListBudgets(ctx context.Context, in *ledgerv1.ListBudgetsRequest, _ ...grpc.CallOption) (*ledgerv1.ListBudgetsResponse, error) {
	return f.listBudgets(ctx, in)
}

func (f *fakeLedger) DeleteBudget(ctx context.Context, in *ledgerv1.DeleteBudgetRequest, _ ...grpc.CallOption) (*ledgerv1.DeleteBudgetResponse, error) {
	return f.deleteBudget(ctx, in)
}

func (f *fakeLedger) CreateTransaction(ctx context.Context, in *ledgerv1.CreateTransactionRequest, _ ...grpc.CallOption) (*ledgerv1.CreateTransactionResponse, error) {
	return f.createTransaction(ctx, in)
}

func (f *fakeLedger) BulkCreateTransactions(ctx context.Context, in *ledgerv1.BulkCreateTransactionsRequest, _ ...grpc.CallOption) (*ledgerv1.BulkCreateTransactionsResponse, error) {
	return f.bulkCreate(ctx, in)
}

func (f *fakeLedger) ListTransactions(ctx context.Context, in *ledgerv1.ListTransactionsRequest, _ ...grpc.CallOption) (*ledgerv1.ListTransactionsResponse, error) {
	return f.listTransactions(ctx, in)
}

func (f *fakeLedger) ImportTransactionsCSV(ctx context.Context, in *ledgerv1.ImportTransactionsCSVRequest, _ ...grpc.CallOption) (*ledgerv1.ImportTransactionsCSVResponse, error) {
	return f.importCSV(ctx, in)
}

func (f *fakeLedger) ExportTransactionsCSV(ctx context.Context, in *ledgerv1.ExportTransactionsCSVRequest, _ ...grpc.CallOption) (*ledgerv1.ExportTransactionsCSVResponse, error) {
	return f.exportCSV(ctx, in)
}

func (f *fakeLedger) GetSummary(ctx context.Context, in *ledgerv1.GetSummaryRequest, _ ...grpc.CallOption) (*ledgerv1.GetSummaryResponse, error) {
	return f.getSummary(ctx, in)
}

// fakeAuth implements authv1.AuthServiceClient.
type fakeAuth struct {
	register func(context.Context, *authv1.RegisterRequest) (*authv1.RegisterResponse, error)
	login    func(context.Context, *authv1.LoginRequest) (*authv1.LoginResponse, error)
	getUser  func(context.Context, *authv1.GetUserRequest) (*authv1.GetUserResponse, error)
}

func (f *fakeAuth) Register(ctx context.Context, in *authv1.RegisterRequest, _ ...grpc.CallOption) (*authv1.RegisterResponse, error) {
	return f.register(ctx, in)
}

func (f *fakeAuth) Login(ctx context.Context, in *authv1.LoginRequest, _ ...grpc.CallOption) (*authv1.LoginResponse, error) {
	return f.login(ctx, in)
}

func (f *fakeAuth) GetUser(ctx context.Context, in *authv1.GetUserRequest, _ ...grpc.CallOption) (*authv1.GetUserResponse, error) {
	return f.getUser(ctx, in)
}

func (f *fakeAuth) ValidateToken(context.Context, *authv1.ValidateTokenRequest, ...grpc.CallOption) (*authv1.ValidateTokenResponse, error) {
	return &authv1.ValidateTokenResponse{Valid: true}, nil
}

func (f *fakeAuth) Ping(context.Context, *authv1.PingRequest, ...grpc.CallOption) (*authv1.PingResponse, error) {
	return &authv1.PingResponse{Status: "ok"}, nil
}

type testEnv struct {
	api    *API
	tokens *jwt.Manager
	ledger *fakeLedger
	auth   *fakeAuth
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	tokens, err := jwt.NewManager("test-secret-0123456789", "spendwise-test", time.Hour)
	if err != nil {
		t.Fatalf("jwt manager: %v", err)
	}

	ledger := &fakeLedger{}
	auth := &fakeAuth{
		register: func(context.Context, *authv1.RegisterRequest) (*authv1.RegisterResponse, error) {
			return &authv1.RegisterResponse{User: &authv1.User{Id: "u-1", Email: "user@example.com"}}, nil
		},
		login: func(context.Context, *authv1.LoginRequest) (*authv1.LoginResponse, error) {
			return &authv1.LoginResponse{AccessToken: "token", TokenType: "Bearer", ExpiresInSeconds: 3600,
				User: &authv1.User{Id: "u-1", Email: "user@example.com"}}, nil
		},
		getUser: func(context.Context, *authv1.GetUserRequest) (*authv1.GetUserResponse, error) {
			return &authv1.GetUserResponse{User: &authv1.User{Id: "u-1", Email: "user@example.com"}}, nil
		},
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	api := New(Deps{
		Ledger:      ledger,
		Auth:        auth,
		Tokens:      tokens,
		Logger:      log,
		Version:     "test",
		OpenAPIPath: "testdata/missing.yaml",
		CORSOrigins: []string{"*"},
	})

	return &testEnv{api: api, tokens: tokens, ledger: ledger, auth: auth}
}

func (e *testEnv) token(t *testing.T) string {
	t.Helper()
	token, _, err := e.tokens.Issue("u-1", "user@example.com")
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	return token
}

func (e *testEnv) request(t *testing.T, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var envelope errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("response is not a JSON error envelope: %v (body=%s)", err, rec.Body.String())
	}
	return envelope.Error
}

func TestPing(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/ping", "", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if payload["status"] != "ok" || payload["service"] != "gateway" {
		t.Fatalf("unexpected payload: %v", payload)
	}
	if rec.Header().Get(requestIDHeader) == "" {
		t.Fatal("X-Request-ID must be set")
	}
}

func TestProtectedEndpointsRequireToken(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	paths := []string{
		"/api/transactions",
		"/api/budgets",
		"/api/reports/summary?from=2026-03-01&to=2026-03-31",
		"/api/auth/me",
	}
	for _, path := range paths {
		rec := env.request(t, http.MethodGet, path, "", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d, want 401", path, rec.Code)
		}
		body := decodeError(t, rec)
		if body.Code != "unauthorized" {
			t.Fatalf("%s: code = %q", path, body.Code)
		}
		if rec.Header().Get("WWW-Authenticate") == "" {
			t.Fatalf("%s: WWW-Authenticate header is missing", path)
		}
	}
}

func TestInvalidTokenIsRejected(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/api/budgets", "", "not-a-token")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestCreateTransactionValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		body      string
		wantField string
	}{
		{name: "missing amount", body: `{"category":"Продукты","date":"2026-03-15"}`, wantField: "amount"},
		{name: "zero amount", body: `{"amount":0,"category":"Продукты","date":"2026-03-15"}`, wantField: "amount"},
		{name: "bad amount", body: `{"amount":"12,50","category":"Продукты","date":"2026-03-15"}`, wantField: "amount"},
		{name: "missing category", body: `{"amount":10,"date":"2026-03-15"}`, wantField: "category"},
		{name: "bad date", body: `{"amount":10,"category":"Продукты","date":"15.03.2026"}`, wantField: "date"},
		{name: "bad kind", body: `{"amount":10,"category":"Продукты","date":"2026-03-15","kind":"transfer"}`, wantField: "kind"},
		{name: "bad currency", body: `{"amount":10,"category":"Продукты","date":"2026-03-15","currency":"RUBLE"}`, wantField: "currency"},
	}

	env := newTestEnv(t)
	env.ledger.createTransaction = func(context.Context, *ledgerv1.CreateTransactionRequest) (*ledgerv1.CreateTransactionResponse, error) {
		t.Fatal("the ledger must not be called for an invalid request")
		return nil, nil
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			rec := env.request(t, http.MethodPost, "/api/transactions", tt.body, env.token(t))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
			}
			body := decodeError(t, rec)
			if body.Code != "validation_error" {
				t.Fatalf("code = %q", body.Code)
			}
			if _, ok := body.Details[tt.wantField]; !ok {
				t.Fatalf("details = %v, want field %q", body.Details, tt.wantField)
			}
		})
	}
}

func TestCreateTransactionSuccess(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	var captured *ledgerv1.CreateTransactionRequest
	env.ledger.createTransaction = func(_ context.Context, in *ledgerv1.CreateTransactionRequest) (*ledgerv1.CreateTransactionResponse, error) {
		captured = in
		return &ledgerv1.CreateTransactionResponse{
			Transaction: &ledgerv1.Transaction{
				Id: "tx-1", Kind: in.GetKind(), AmountMinor: in.GetAmountMinor(), Currency: "RUB",
				Category: in.GetCategory(), Description: in.GetDescription(), OccurredAt: in.GetOccurredAt(),
				Source: "api", CreatedAt: timestamppb.Now(),
			},
			BudgetStatus: &ledgerv1.BudgetStatus{HasBudget: true, LimitMinor: 100000, SpentMinor: in.GetAmountMinor(), UsagePercent: 15},
		}, nil
	}

	rec := env.request(t, http.MethodPost, "/api/transactions",
		`{"amount":"1500.50","category":"Продукты","description":"Пятёрочка","date":"2026-03-15"}`,
		env.token(t))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body=%s)", rec.Code, rec.Body.String())
	}
	if captured.GetAmountMinor() != 150050 {
		t.Fatalf("amount_minor = %d, want 150050", captured.GetAmountMinor())
	}
	if captured.GetKind() != "expense" {
		t.Fatalf("kind = %q, want the default expense", captured.GetKind())
	}
	if captured.GetOccurredAt() != "2026-03-15" {
		t.Fatalf("occurred_at = %q", captured.GetOccurredAt())
	}

	var payload struct {
		Transaction struct {
			Amount      json.Number `json:"amount"`
			AmountMinor int64       `json:"amount_minor"`
			Category    string      `json:"category"`
		} `json:"transaction"`
		BudgetStatus struct {
			HasBudget bool `json:"has_budget"`
		} `json:"budget_status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if payload.Transaction.Amount.String() != "1500.50" {
		t.Fatalf("amount = %q, want 1500.50", payload.Transaction.Amount.String())
	}
	if payload.Transaction.AmountMinor != 150050 {
		t.Fatalf("amount_minor = %d", payload.Transaction.AmountMinor)
	}
	if !payload.BudgetStatus.HasBudget {
		t.Fatal("budget_status.has_budget must be true")
	}
}

func TestCreateTransactionBudgetExceeded(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.ledger.createTransaction = func(context.Context, *ledgerv1.CreateTransactionRequest) (*ledgerv1.CreateTransactionResponse, error) {
		st := status.New(codes.FailedPrecondition, `budget exceeded for category "Продукты": limit 15000.00, already spent 10000.00, requested 7000.00`)
		withDetails, err := st.WithDetails(&errdetails.ErrorInfo{
			Reason:   "budget_exceeded",
			Domain:   "spendwise",
			Metadata: map[string]string{"category": "Продукты", "limit": "15000.00", "spent": "10000.00"},
		})
		if err != nil {
			t.Fatalf("with details: %v", err)
		}
		return nil, withDetails.Err()
	}

	rec := env.request(t, http.MethodPost, "/api/transactions",
		`{"amount":7000,"category":"Продукты","date":"2026-03-15"}`, env.token(t))

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	body := decodeError(t, rec)
	if body.Code != "budget_exceeded" {
		t.Fatalf("code = %q, want budget_exceeded", body.Code)
	}
	if body.Details["category"] != "Продукты" {
		t.Fatalf("details = %v", body.Details)
	}
	if !strings.Contains(body.Message, "budget exceeded") {
		t.Fatalf("message = %q", body.Message)
	}
}

func TestBudgetsUpsertStatusCodes(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	created := true
	env.ledger.createBudget = func(_ context.Context, in *ledgerv1.CreateBudgetRequest) (*ledgerv1.CreateBudgetResponse, error) {
		return &ledgerv1.CreateBudgetResponse{Created: created, Budget: &ledgerv1.Budget{
			Id: "b-1", Category: in.GetCategory(), Period: in.GetPeriod(), LimitMinor: in.GetLimitMinor(),
			Currency: "RUB", CreatedAt: timestamppb.Now(), UpdatedAt: timestamppb.Now(),
		}}, nil
	}

	body := `{"category":"Продукты","period":"2026-03","amount":15000}`
	rec := env.request(t, http.MethodPost, "/api/budgets", body, env.token(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, want 201 (body=%s)", rec.Code, rec.Body.String())
	}

	created = false
	rec = env.request(t, http.MethodPost, "/api/budgets", body, env.token(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert: status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestBudgetRequestValidation(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.ledger.createBudget = func(context.Context, *ledgerv1.CreateBudgetRequest) (*ledgerv1.CreateBudgetResponse, error) {
		t.Fatal("the ledger must not be called for an invalid request")
		return nil, nil
	}

	cases := []struct {
		body  string
		field string
	}{
		{body: `{"category":"Продукты","period":"2026-3","amount":100}`, field: "period"},
		{body: `{"category":"","amount":100}`, field: "category"},
		{body: `{"category":"Продукты"}`, field: "amount"},
		{body: `{"category":"Продукты","amount":-5}`, field: "amount"},
	}
	for _, tc := range cases {
		rec := env.request(t, http.MethodPost, "/api/budgets", tc.body, env.token(t))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s: status = %d, want 400", tc.body, rec.Code)
		}
		body := decodeError(t, rec)
		if _, ok := body.Details[tc.field]; !ok {
			t.Fatalf("body %s: details = %v, want %q", tc.body, body.Details, tc.field)
		}
	}
}

func TestSummaryCacheHeader(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	cached := true
	env.ledger.getSummary = func(_ context.Context, in *ledgerv1.GetSummaryRequest) (*ledgerv1.GetSummaryResponse, error) {
		if in.GetFromDate() != "2026-03-01" || in.GetToDate() != "2026-03-31" {
			t.Fatalf("unexpected range %s..%s", in.GetFromDate(), in.GetToDate())
		}
		return &ledgerv1.GetSummaryResponse{
			Cached: cached,
			Summary: &ledgerv1.Summary{
				FromDate: "2026-03-01", ToDate: "2026-03-31", Currency: "RUB",
				TotalSpentMinor: 70000, TotalIncomeMinor: 200000, NetMinor: 130000,
				BudgetLimitMinor: 75000, BudgetSpentMinor: 67000, BudgetUsagePercent: 89.33,
				GeneratedAt: timestamppb.Now(),
				Categories: []*ledgerv1.CategoryReport{
					{Category: "Продукты", SpentMinor: 42000, LimitMinor: 50000, RemainingMinor: 8000, UsagePercent: 84, TransactionsCount: 4},
				},
			},
		}, nil
	}

	rec := env.request(t, http.MethodGet, "/api/reports/summary?from=2026-03-01&to=2026-03-31", "", env.token(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Cache"); got != "HIT" {
		t.Fatalf("X-Cache = %q, want HIT", got)
	}

	var payload struct {
		TotalSpent      json.Number `json:"total_spent"`
		TotalSpentMinor int64       `json:"total_spent_minor"`
		Cached          bool        `json:"cached"`
		Categories      []struct {
			Category string `json:"category"`
		} `json:"categories"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if payload.TotalSpent.String() != "700.00" {
		t.Fatalf("total_spent = %q, want 700.00", payload.TotalSpent.String())
	}
	if !payload.Cached || len(payload.Categories) != 1 {
		t.Fatalf("payload = %+v", payload)
	}

	cached = false
	rec = env.request(t, http.MethodGet, "/api/reports/summary?from=2026-03-01&to=2026-03-31", "", env.token(t))
	if got := rec.Header().Get("X-Cache"); got != "MISS" {
		t.Fatalf("X-Cache = %q, want MISS", got)
	}
}

func TestSummaryRequiresRange(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/api/reports/summary?from=2026-03-01", "", env.token(t))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	body := decodeError(t, rec)
	if _, ok := body.Details["to"]; !ok {
		t.Fatalf("details = %v", body.Details)
	}
}

func TestExportCSV(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.ledger.exportCSV = func(context.Context, *ledgerv1.ExportTransactionsCSVRequest) (*ledgerv1.ExportTransactionsCSVResponse, error) {
		return &ledgerv1.ExportTransactionsCSVResponse{
			CsvData:  []byte("date,category,kind,amount,description\n2026-03-01,Продукты,expense,1500.00,Пятёрочка\n"),
			Filename: "transactions_2026-03-01_2026-03-31.csv",
			Rows:     1,
		}, nil
	}

	rec := env.request(t, http.MethodGet, "/api/transactions/export.csv?from=2026-03-01&to=2026-03-31", "", env.token(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if !strings.Contains(rec.Body.String(), "2026-03-01,Продукты,expense,1500.00") {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestImportCSVForwardsBody(t *testing.T) {
	t.Parallel()

	csvBody := "date,category,amount\n2026-03-01,Продукты,1500.00\n"

	env := newTestEnv(t)
	env.ledger.importCSV = func(_ context.Context, in *ledgerv1.ImportTransactionsCSVRequest) (*ledgerv1.ImportTransactionsCSVResponse, error) {
		if string(in.GetCsvData()) != csvBody {
			t.Fatalf("csv_data = %q", string(in.GetCsvData()))
		}
		if !in.GetDryRun() {
			t.Fatal("dry_run must be forwarded")
		}
		return &ledgerv1.ImportTransactionsCSVResponse{
			Total: 1, Imported: 0, Failed: 1, DryRun: true,
			Errors: []*ledgerv1.ImportError{{Line: 2, Message: "amount: invalid", Raw: "2026-03-01,Продукты,abc"}},
		}, nil
	}

	req := httptest.NewRequest(http.MethodPost, "/api/transactions/import?dry_run=true", strings.NewReader(csvBody))
	req.Header.Set("Content-Type", "text/csv")
	req.Header.Set("Authorization", "Bearer "+env.token(t))
	rec := httptest.NewRecorder()
	env.api.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var payload struct {
		Total  int32 `json:"total"`
		Failed int32 `json:"failed"`
		DryRun bool  `json:"dry_run"`
		Errors []struct {
			Line int32 `json:"line"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if payload.Total != 1 || payload.Failed != 1 || !payload.DryRun || len(payload.Errors) != 1 {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestBulkValidation(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.ledger.bulkCreate = func(context.Context, *ledgerv1.BulkCreateTransactionsRequest) (*ledgerv1.BulkCreateTransactionsResponse, error) {
		t.Fatal("the ledger must not be called for an invalid request")
		return nil, nil
	}

	rec := env.request(t, http.MethodPost, "/api/transactions/bulk",
		`{"items":[{"amount":10,"category":"Кафе","date":"2026-03-01"},{"amount":0,"category":"Кафе","date":"2026-03-01"}]}`,
		env.token(t))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}
	body := decodeError(t, rec)
	if _, ok := body.Details["items[1].amount"]; !ok {
		t.Fatalf("details = %v", body.Details)
	}
}

func TestBulkSuccess(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.ledger.bulkCreate = func(_ context.Context, in *ledgerv1.BulkCreateTransactionsRequest) (*ledgerv1.BulkCreateTransactionsResponse, error) {
		if len(in.GetItems()) != 2 {
			t.Fatalf("items = %d", len(in.GetItems()))
		}
		return &ledgerv1.BulkCreateTransactionsResponse{
			Total: 2, Accepted: 1, Rejected: 1,
			Items: []*ledgerv1.BulkItemResult{
				{Index: 0, Status: "created", Transaction: &ledgerv1.Transaction{Id: "tx-1", AmountMinor: 1000}},
				{Index: 1, Status: "rejected", ErrorCode: "budget_exceeded", ErrorMessage: "budget exceeded"},
			},
		}, nil
	}

	rec := env.request(t, http.MethodPost, "/api/transactions/bulk",
		`{"items":[{"amount":10,"category":"Кафе","date":"2026-03-01"},{"amount":20,"category":"Кафе","date":"2026-03-02"}]}`,
		env.token(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var payload struct {
		Accepted int `json:"accepted"`
		Rejected int `json:"rejected"`
		Items    []struct {
			Status string `json:"status"`
			Code   string `json:"code"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if payload.Accepted != 1 || payload.Rejected != 1 || len(payload.Items) != 2 {
		t.Fatalf("payload = %+v", payload)
	}
	if payload.Items[1].Code != "budget_exceeded" {
		t.Fatalf("item code = %q", payload.Items[1].Code)
	}
}

func TestRegisterAndLogin(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	rec := env.request(t, http.MethodPost, "/api/auth/register",
		`{"email":"user@example.com","password":"secret123","name":"Иван"}`, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: status = %d (body=%s)", rec.Code, rec.Body.String())
	}

	rec = env.request(t, http.MethodPost, "/api/auth/register",
		`{"email":"not-an-email","password":"short"}`, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("register invalid: status = %d", rec.Code)
	}

	rec = env.request(t, http.MethodPost, "/api/auth/login",
		`{"email":"user@example.com","password":"secret123"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login: status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	var payload struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if payload.AccessToken == "" || payload.TokenType != "Bearer" || payload.ExpiresIn != 3600 {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestMe(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/api/auth/me", "", env.token(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "user@example.com") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestNotFoundAndMethodNotAllowed(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)

	rec := env.request(t, http.MethodGet, "/api/does-not-exist", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if body := decodeError(t, rec); body.Code != "not_found" {
		t.Fatalf("code = %q", body.Code)
	}

	rec = env.request(t, http.MethodPut, "/api/transactions", "", env.token(t))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if body := decodeError(t, rec); body.Code != "method_not_allowed" {
		t.Fatalf("code = %q", body.Code)
	}
	if allow := rec.Header().Get("Allow"); allow == "" {
		t.Fatal("Allow header is missing")
	}
}

func TestHealth(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	rec := env.request(t, http.MethodGet, "/health", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}

	env.ledger.ping = func(context.Context) (*ledgerv1.PingResponse, error) {
		return nil, status.Error(codes.Unavailable, "ledger is down")
	}
	rec = env.request(t, http.MethodGet, "/health", "", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestInvalidJSONBody(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	rec := env.request(t, http.MethodPost, "/api/transactions", `{"amount":`, env.token(t))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if body := decodeError(t, rec); body.Code != "invalid_json" {
		t.Fatalf("code = %q", body.Code)
	}
}

func TestAmountParsingInGateway(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw      string
		want     int64
		wantCode string
	}{
		{raw: `1250.75`, want: 125075},
		{raw: `"1250.75"`, want: 125075},
		{raw: `10`, want: 1000},
		{raw: `"0.01"`, want: 1},
		{raw: `"abc"`, wantCode: "amount"},
		{raw: `1.234`, wantCode: "amount"},
	}
	for _, tt := range tests {
		var m Money
		if err := json.Unmarshal([]byte(tt.raw), &m); err != nil {
			t.Fatalf("unmarshal %s: %v", tt.raw, err)
		}
		if tt.wantCode != "" {
			if m.Err == nil {
				t.Fatalf("%s: expected an error", tt.raw)
			}
			continue
		}
		if m.Err != nil {
			t.Fatalf("%s: unexpected error: %v", tt.raw, m.Err)
		}
		if m.Minor != tt.want {
			t.Fatalf("%s: minor = %d, want %d", tt.raw, m.Minor, tt.want)
		}
	}
}

func TestCORSPreflight(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	req := httptest.NewRequest(http.MethodOptions, "/api/transactions", nil)
	req.Header.Set("Origin", "https://docs.google.com")
	rec := httptest.NewRecorder()
	env.api.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("CORS header = %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestTimestampFormattingInJSON(t *testing.T) {
	t.Parallel()

	moment := time.Date(2026, 3, 15, 12, 30, 0, 0, time.UTC)
	budget := budgetFromProto(&ledgerv1.Budget{
		Id: "b-1", Category: "Продукты", Period: "2026-03", LimitMinor: 150000, Currency: "RUB",
		CreatedAt: timestamppb.New(moment), UpdatedAt: timestamppb.New(moment),
	})
	raw, err := json.Marshal(budget)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"created_at":"2026-03-15T12:30:00Z"`) {
		t.Fatalf("json = %s", raw)
	}
	if !strings.Contains(string(raw), `"limit":1500.00`) {
		t.Fatalf("json = %s", raw)
	}
}

func TestDeleteBudget(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.ledger.deleteBudget = func(_ context.Context, in *ledgerv1.DeleteBudgetRequest) (*ledgerv1.DeleteBudgetResponse, error) {
		if in.GetCategory() != "Продукты" {
			t.Fatalf("category = %q", in.GetCategory())
		}
		return &ledgerv1.DeleteBudgetResponse{Deleted: true}, nil
	}

	rec := env.request(t, http.MethodDelete, "/api/budgets/Продукты?period=2026-03", "", env.token(t))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body=%s)", rec.Code, rec.Body.String())
	}

	env.ledger.deleteBudget = func(context.Context, *ledgerv1.DeleteBudgetRequest) (*ledgerv1.DeleteBudgetResponse, error) {
		st := status.New(codes.NotFound, "budget does not exist")
		withDetails, _ := st.WithDetails(&errdetails.ErrorInfo{Reason: "not_found", Domain: "spendwise"})
		return nil, withDetails.Err()
	}
	rec = env.request(t, http.MethodDelete, "/api/budgets/Нет?period=2026-03", "", env.token(t))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestListBudgets(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.ledger.listBudgets = func(_ context.Context, in *ledgerv1.ListBudgetsRequest) (*ledgerv1.ListBudgetsResponse, error) {
		if in.GetPeriod() != "2026-03" {
			t.Fatalf("period = %q", in.GetPeriod())
		}
		return &ledgerv1.ListBudgetsResponse{Items: []*ledgerv1.Budget{
			{Id: "b-1", Category: "Продукты", Period: "2026-03", LimitMinor: 150000, SpentMinor: 100000, Currency: "RUB"},
		}}, nil
	}

	rec := env.request(t, http.MethodGet, "/api/budgets?period=2026-03", "", env.token(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"period":"2026-03"`) || !strings.Contains(body, `"category":"Продукты"`) {
		t.Fatalf("body = %s", body)
	}
	if !strings.Contains(body, `"limit":1500.00`) {
		t.Fatalf("body = %s", body)
	}
}

func TestSummaryCSV(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.ledger.getSummary = func(context.Context, *ledgerv1.GetSummaryRequest) (*ledgerv1.GetSummaryResponse, error) {
		return &ledgerv1.GetSummaryResponse{
			Cached: true,
			Summary: &ledgerv1.Summary{
				FromDate: "2026-03-01", ToDate: "2026-03-31", Currency: "RUB",
				TotalSpentMinor: 70000, BudgetLimitMinor: 75000, BudgetSpentMinor: 67000,
				Categories: []*ledgerv1.CategoryReport{
					{Category: "Продукты", SpentMinor: 42000, LimitMinor: 50000, RemainingMinor: 8000, UsagePercent: 84, TransactionsCount: 4},
				},
			},
		}, nil
	}

	rec := env.request(t, http.MethodGet, "/api/reports/summary.csv?from=2026-03-01&to=2026-03-31", "", env.token(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (body=%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("Content-Type = %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Продукты,420.00,500.00,80.00,84.00,false,4") {
		t.Fatalf("body = %q", body)
	}
	if !strings.Contains(body, "TOTAL,700.00") {
		t.Fatalf("body = %q", body)
	}
}

func TestGetBudget(t *testing.T) {
	t.Parallel()

	env := newTestEnv(t)
	env.ledger.listBudgets = func(context.Context, *ledgerv1.ListBudgetsRequest) (*ledgerv1.ListBudgetsResponse, error) {
		return &ledgerv1.ListBudgetsResponse{Items: []*ledgerv1.Budget{
			{Id: "b-1", Category: "Продукты", Period: "2026-03", LimitMinor: 150000, Currency: "RUB"},
		}}, nil
	}

	rec := env.request(t, http.MethodGet, "/api/budgets/Продукты?period=2026-03", "", env.token(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"category":"Продукты"`) {
		t.Fatalf("body = %s", rec.Body.String())
	}

	rec = env.request(t, http.MethodGet, "/api/budgets/Кафе?period=2026-03", "", env.token(t))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if body := decodeError(t, rec); body.Code != "not_found" {
		t.Fatalf("code = %q", body.Code)
	}
}

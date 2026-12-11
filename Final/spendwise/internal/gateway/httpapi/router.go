package httpapi

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	authv1 "github.com/spendwise/spendwise/gen/go/auth/v1"
	ledgerv1 "github.com/spendwise/spendwise/gen/go/ledger/v1"
	"github.com/spendwise/spendwise/internal/platform/jwt"
)

// Deps are the dependencies of the HTTP API.
type Deps struct {
	Ledger      ledgerv1.LedgerServiceClient
	Auth        authv1.AuthServiceClient
	Tokens      *jwt.Manager
	Logger      *slog.Logger
	Version     string
	OpenAPIPath string
	CORSOrigins []string
}

// API is the HTTP gateway: it authenticates, validates, calls gRPC and maps
// the results back to JSON.
type API struct {
	ledger      ledgerv1.LedgerServiceClient
	auth        authv1.AuthServiceClient
	tokens      *jwt.Manager
	log         *slog.Logger
	version     string
	openapiPath string
	corsOrigins []string
	handler     http.Handler
}

// New builds the API and its routing table.
func New(d Deps) *API {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if len(d.CORSOrigins) == 0 {
		d.CORSOrigins = []string{"*"}
	}
	if d.OpenAPIPath == "" {
		d.OpenAPIPath = "api/openapi.yaml"
	}

	api := &API{
		ledger:      d.Ledger,
		auth:        d.Auth,
		tokens:      d.Tokens,
		log:         d.Logger,
		version:     d.Version,
		openapiPath: d.OpenAPIPath,
		corsOrigins: d.CORSOrigins,
	}

	mux := http.NewServeMux()
	for _, route := range api.routes() {
		mux.HandleFunc(route.pattern, api.dispatch(route))
	}
	mux.HandleFunc("/", api.writeNotFound)

	var handler http.Handler = mux
	handler = api.withLogging(handler)
	handler = api.withRequestID(handler)
	handler = api.withCORS(handler)
	handler = api.withRecovery(handler)
	api.handler = handler
	return api
}

// ServeHTTP implements http.Handler.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.handler.ServeHTTP(w, r)
}

// route is one path of the API with its per-method handlers.
type route struct {
	pattern   string
	protected bool
	handlers  map[string]http.HandlerFunc
}

func (a *API) routes() []route {
	return []route{
		{pattern: "/ping", handlers: map[string]http.HandlerFunc{http.MethodGet: a.handlePing}},
		{pattern: "/health", handlers: map[string]http.HandlerFunc{http.MethodGet: a.handleHealth}},
		{pattern: "/openapi.yaml", handlers: map[string]http.HandlerFunc{http.MethodGet: a.handleOpenAPI}},
		{pattern: "/docs", handlers: map[string]http.HandlerFunc{http.MethodGet: a.handleDocs}},

		{pattern: "/api/auth/register", handlers: map[string]http.HandlerFunc{http.MethodPost: a.handleRegister}},
		{pattern: "/api/auth/login", handlers: map[string]http.HandlerFunc{http.MethodPost: a.handleLogin}},
		{pattern: "/api/auth/me", protected: true, handlers: map[string]http.HandlerFunc{http.MethodGet: a.handleMe}},

		{pattern: "/api/budgets", protected: true, handlers: map[string]http.HandlerFunc{
			http.MethodPost: a.handleCreateBudget,
			http.MethodGet:  a.handleListBudgets,
		}},
		{pattern: "/api/budgets/{category}", protected: true, handlers: map[string]http.HandlerFunc{
			http.MethodDelete: a.handleDeleteBudget,
			http.MethodGet:    a.handleGetBudget,
		}},

		{pattern: "/api/transactions", protected: true, handlers: map[string]http.HandlerFunc{
			http.MethodPost: a.handleCreateTransaction,
			http.MethodGet:  a.handleListTransactions,
		}},
		{pattern: "/api/transactions/bulk", protected: true, handlers: map[string]http.HandlerFunc{
			http.MethodPost: a.handleBulkCreate,
		}},
		{pattern: "/api/transactions/import", protected: true, handlers: map[string]http.HandlerFunc{
			http.MethodPost: a.handleImportCSV,
		}},
		{pattern: "/api/transactions/export.csv", protected: true, handlers: map[string]http.HandlerFunc{
			http.MethodGet: a.handleExportCSV,
		}},
		{pattern: "/api/reports/summary", protected: true, handlers: map[string]http.HandlerFunc{
			http.MethodGet: a.handleSummary,
		}},
		{pattern: "/api/reports/summary.csv", protected: true, handlers: map[string]http.HandlerFunc{
			http.MethodGet: a.handleSummaryCSV,
		}},
	}
}

func (a *API) dispatch(r route) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		handler, ok := r.handlers[req.Method]
		if !ok {
			if req.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			allowed := make([]string, 0, len(r.handlers))
			for method := range r.handlers {
				allowed = append(allowed, method)
			}
			sort.Strings(allowed)
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
				fmt.Sprintf("method %s is not allowed for %s", req.Method, r.pattern), nil)
			return
		}
		if r.protected {
			a.withAuth(handler)(w, req)
			return
		}
		handler(w, req)
	}
}

// handlePing is the liveness probe used by docker compose and by the tunnel
// checks; it answers 200 even when the downstream services are down.
func (a *API) handlePing(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"service": "gateway",
		"version": a.version,
		"time":    nowUTC(),
	})
}

// handleOpenAPI serves the OpenAPI document from disk.
func (a *API) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	data, err := os.ReadFile(filepath.Clean(a.openapiPath))
	if err != nil {
		a.log.Warn("openapi spec is not readable",
			"path", a.openapiPath,
			"error", err.Error(),
		)
		writeError(w, http.StatusNotFound, "not_found",
			"the OpenAPI document is not deployed with this binary", map[string]string{"path": a.openapiPath})
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// handleDocs serves a Swagger UI page that loads /openapi.yaml.
func (a *API) handleDocs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(swaggerHTML))
}

const swaggerHTML = `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Spendwise API</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.ui = SwaggerUIBundle({ url: '/openapi.yaml', dom_id: '#swagger-ui', deepLinking: true });
  </script>
</body>
</html>
`

package httpapi

import (
	"context"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/spendwise/spendwise/internal/platform/authn"
)

type contextKey string

const requestIDKey contextKey = "request_id"

// requestIDHeader is echoed back to the client and logged with every line.
const requestIDHeader = "X-Request-ID"

// statusRecorder captures the response status for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

// withRecovery turns a panic into a 500 JSON response.
func (a *API) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				a.log.Error("panic recovered",
					"path", r.URL.Path,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				writeError(w, http.StatusInternalServerError, "internal_error", "internal error", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// withRequestID assigns (or propagates) a request id.
func (a *API) withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get(requestIDHeader))
		if id == "" {
			id = uuid.NewString()
		}
		w.Header().Set(requestIDHeader, id)
		r = r.WithContext(withRequestID(r.Context(), id))
		next.ServeHTTP(w, r)
	})
}

// withLogging logs method, path, status and duration of every request.
func (a *API) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"duration_ms", float64(time.Since(start).Microseconds()) / 1000.0,
			"request_id", requestIDFrom(r.Context()),
			"remote_addr", r.RemoteAddr,
		}
		if userID, ok := authn.UserIDFromContext(r.Context()); ok {
			attrs = append(attrs, "user_id", userID)
		}

		switch {
		case status >= 500:
			a.log.Error("http request", attrs...)
		case status >= 400:
			a.log.Warn("http request", attrs...)
		default:
			a.log.Info("http request", attrs...)
		}
	})
}

// withCORS answers pre-flight requests and adds the CORS headers. Google Apps
// Script calls the API from google.com, so the gateway has to allow it.
func (a *API) withCORS(next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(a.corsOrigins))
	allowAll := false
	for _, origin := range a.corsOrigins {
		if origin == "*" {
			allowAll = true
			continue
		}
		allowed[origin] = struct{}{}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			_, listed := allowed[origin]
			if allowAll || listed {
				if allowAll {
					w.Header().Set("Access-Control-Allow-Origin", "*")
				} else {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					w.Header().Add("Vary", "Origin")
				}
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID")
				w.Header().Set("Access-Control-Expose-Headers", "X-Request-ID, X-Cache")
				w.Header().Set("Access-Control-Max-Age", "600")
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// withAuth validates the bearer token and puts the identity into the context.
func (a *API) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		if header == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="spendwise"`)
			writeError(w, http.StatusUnauthorized, "unauthorized",
				"authorization header is missing", map[string]string{"header": "Authorization"})
			return
		}
		if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
			w.Header().Set("WWW-Authenticate", `Bearer realm="spendwise"`)
			writeError(w, http.StatusUnauthorized, "unauthorized",
				"authorization header must use the Bearer scheme", nil)
			return
		}

		raw := strings.TrimSpace(header[len("Bearer "):])
		identity, err := a.tokens.Verify(raw)
		if err != nil {
			a.log.Warn("invalid token", "path", r.URL.Path, "error", err.Error())
			w.Header().Set("WWW-Authenticate", `Bearer realm="spendwise", error="invalid_token"`)
			writeError(w, http.StatusUnauthorized, "unauthorized",
				"token is invalid or expired", nil)
			return
		}

		ctx := authn.WithToken(r.Context(), raw)
		ctx = authn.WithUserID(ctx, identity.UserID)
		ctx = authn.WithEmail(ctx, identity.Email)
		next(w, r.WithContext(ctx))
	}
}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

func requestIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey).(string); ok {
		return v
	}
	return ""
}

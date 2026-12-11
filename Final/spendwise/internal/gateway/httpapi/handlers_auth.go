package httpapi

import (
	"net/http"
	"strings"

	authv1 "github.com/spendwise/spendwise/gen/go/auth/v1"
)

// registerRequest is the body of POST /api/auth/register.
type registerRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

// loginRequest is the body of POST /api/auth/login.
type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (a *API) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := decodeJSON(r, &req); err != nil {
		a.writeDecodeError(w, err)
		return
	}

	validation := newValidationError()
	email := strings.TrimSpace(req.Email)
	if email == "" {
		validation.add("email", "is required")
	} else if len(email) > 254 || !strings.Contains(email, "@") {
		validation.add("email", "must be a valid e-mail address")
	}
	if len(req.Password) < 8 {
		validation.add("password", "must be at least 8 characters long")
	}
	if len(req.Password) > 72 {
		validation.add("password", "must be at most 72 bytes long")
	}
	if len([]rune(req.Name)) > 100 {
		validation.add("name", "must be at most 100 characters long")
	}
	if !validation.empty() {
		a.badRequest(w, validation.details())
		return
	}

	resp, err := a.auth.Register(r.Context(), &authv1.RegisterRequest{
		Email:    email,
		Password: req.Password,
		Name:     strings.TrimSpace(req.Name),
	})
	if err != nil {
		a.grpcError(w, r, err, "auth.Register")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{"user": userFromProto(resp.GetUser())})
}

func (a *API) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		a.writeDecodeError(w, err)
		return
	}

	validation := newValidationError()
	if strings.TrimSpace(req.Email) == "" {
		validation.add("email", "is required")
	}
	if req.Password == "" {
		validation.add("password", "is required")
	}
	if !validation.empty() {
		a.badRequest(w, validation.details())
		return
	}

	resp, err := a.auth.Login(r.Context(), &authv1.LoginRequest{
		Email:    req.Email,
		Password: req.Password,
	})
	if err != nil {
		a.grpcError(w, r, err, "auth.Login")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": resp.GetAccessToken(),
		"token_type":   resp.GetTokenType(),
		"expires_in":   resp.GetExpiresInSeconds(),
		"user":         userFromProto(resp.GetUser()),
	})
}

func (a *API) handleMe(w http.ResponseWriter, r *http.Request) {
	resp, err := a.auth.GetUser(r.Context(), &authv1.GetUserRequest{})
	if err != nil {
		a.grpcError(w, r, err, "auth.GetUser")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": userFromProto(resp.GetUser())})
}

func (a *API) handleHealth(w http.ResponseWriter, r *http.Request) {
	type dependency struct {
		Name      string  `json:"name"`
		Status    string  `json:"status"`
		LatencyMS float64 `json:"latency_ms"`
		Error     string  `json:"error,omitempty"`
	}

	ctx := r.Context()
	dependencies := make([]dependency, 0, 2)
	healthy := true

	start := nowUTC()
	if _, err := a.ledger.Ping(ctx, nil); err != nil {
		healthy = false
		dependencies = append(dependencies, dependency{Name: "ledger", Status: "down", LatencyMS: millisSince(start), Error: err.Error()})
	} else {
		dependencies = append(dependencies, dependency{Name: "ledger", Status: "ok", LatencyMS: millisSince(start)})
	}

	start = nowUTC()
	if _, err := a.auth.Ping(ctx, nil); err != nil {
		healthy = false
		dependencies = append(dependencies, dependency{Name: "auth", Status: "down", LatencyMS: millisSince(start), Error: err.Error()})
	} else {
		dependencies = append(dependencies, dependency{Name: "auth", Status: "ok", LatencyMS: millisSince(start)})
	}

	status := http.StatusOK
	state := "ok"
	if !healthy {
		status = http.StatusServiceUnavailable
		state = "degraded"
	}
	writeJSON(w, status, map[string]any{
		"status":       state,
		"service":      "gateway",
		"version":      a.version,
		"dependencies": dependencies,
		"time":         nowUTC(),
	})
}

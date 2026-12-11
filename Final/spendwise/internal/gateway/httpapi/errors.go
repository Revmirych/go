package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"google.golang.org/grpc/codes"

	"github.com/spendwise/spendwise/internal/platform/grpcerr"
)

// grpcError converts a gRPC error into the unified HTTP error envelope.
func (a *API) grpcError(w http.ResponseWriter, r *http.Request, err error, operation string) {
	detail := grpcerr.Parse(err)
	status := httpStatus(detail.Code)

	if status >= http.StatusInternalServerError {
		a.log.Error("upstream call failed",
			"path", r.URL.Path,
			"operation", operation,
			"code", detail.Code.String(),
			"error", detail.Message,
		)
	} else {
		a.log.Warn("request rejected by upstream service",
			"path", r.URL.Path,
			"operation", operation,
			"code", detail.Code.String(),
			"reason", detail.Reason,
		)
	}

	message := detail.Message
	if message == "" {
		message = http.StatusText(status)
	}
	// Never leak transport internals (DNS errors, addresses) to a client.
	switch detail.Code {
	case codes.Unavailable:
		message = "service is temporarily unavailable, please retry"
	case codes.Internal, codes.Unknown, codes.DataLoss:
		message = "internal error"
	}
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="spendwise"`)
	}

	details := detail.Metadata
	if detail.Code == codes.InvalidArgument {
		if details == nil {
			details = map[string]string{}
		}
		if _, ok := details["field"]; !ok {
			if field, _, found := strings.Cut(message, ":"); found {
				details["field"] = field
			}
		}
	}

	writeError(w, status, detail.Reason, message, details)
}

// httpStatus maps a gRPC code to the HTTP status used by the API.
func httpStatus(code codes.Code) int {
	switch code {
	case codes.OK:
		return http.StatusOK
	case codes.InvalidArgument, codes.OutOfRange:
		return http.StatusBadRequest
	case codes.Unauthenticated:
		return http.StatusUnauthorized
	case codes.PermissionDenied:
		return http.StatusForbidden
	case codes.NotFound:
		return http.StatusNotFound
	case codes.AlreadyExists, codes.Aborted, codes.FailedPrecondition:
		return http.StatusConflict
	case codes.ResourceExhausted:
		return http.StatusTooManyRequests
	case codes.Canceled:
		return 499 // client closed request
	case codes.DeadlineExceeded:
		return http.StatusGatewayTimeout
	case codes.Unimplemented:
		return http.StatusNotImplemented
	case codes.Unavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// badRequest writes a validation error envelope with per-field details.
func (a *API) badRequest(w http.ResponseWriter, fields map[string]string) {
	writeError(w, http.StatusBadRequest, "validation_error", joinFieldErrors(fields), fields)
}

// writeDecodeError reports a malformed request body.
func (a *API) writeDecodeError(w http.ResponseWriter, err error) {
	writeError(w, http.StatusBadRequest, "invalid_json", err.Error(), nil)
}

// writeNotFound is the fallback for unknown routes.
func (a *API) writeNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not_found",
		fmt.Sprintf("route %s %s does not exist", r.Method, r.URL.Path), nil)
}

// joinFieldErrors renders "field: message" pairs in a deterministic order.
func joinFieldErrors(fields map[string]string) string {
	if len(fields) == 0 {
		return "request validation failed"
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s: %s", key, fields[key]))
	}
	return strings.Join(parts, "; ")
}

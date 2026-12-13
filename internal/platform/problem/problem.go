package problem

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

type traceKeyType struct{}

var traceContextKey = traceKeyType{}

// WithTraceID stores a request trace identifier in context.
func WithTraceID(ctx context.Context, traceID string) context.Context {
	return context.WithValue(ctx, traceContextKey, traceID)
}

// TraceIDFromContext extracts the trace identifier from context, if present.
func TraceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if val, ok := ctx.Value(traceContextKey).(string); ok {
		return val
	}
	return ""
}

// Detail represents an RFC 9457 Problem Details payload.
type Detail struct {
	Type        string            `json:"type"`
	Title       string            `json:"title"`
	Status      int               `json:"status"`
	Detail      string            `json:"detail"`
	Code        string            `json:"code"`
	FieldErrors map[string]string `json:"fieldErrors,omitempty"`
	Timestamp   string            `json:"timestamp"`
	TraceID     string            `json:"traceId,omitempty"`
	Extensions  map[string]any    `json:"-"`
}

// MarshalJSON merges optional extension properties onto the top-level RFC 9457 object.
func (d Detail) MarshalJSON() ([]byte, error) {
	payload := map[string]any{
		"type":      d.Type,
		"title":     d.Title,
		"status":    d.Status,
		"detail":    d.Detail,
		"code":      d.Code,
		"timestamp": d.Timestamp,
	}
	if len(d.FieldErrors) > 0 {
		payload["fieldErrors"] = d.FieldErrors
	}
	if d.TraceID != "" {
		payload["traceId"] = d.TraceID
	}
	for k, v := range d.Extensions {
		if _, reserved := payload[k]; !reserved {
			payload[k] = v
		}
	}
	return json.Marshal(payload)
}

// AppError represents a structured domain or HTTP error mapped to RFC 9457.
type AppError struct {
	Status      int
	Code        string
	Title       string
	Detail      string
	FieldErrors map[string]string
	Extensions  map[string]any
	Cause       error
}

func (e *AppError) Error() string {
	if e.Cause != nil {
		return e.Code + ": " + e.Detail + " (" + e.Cause.Error() + ")"
	}
	return e.Code + ": " + e.Detail
}

func (e *AppError) Unwrap() error {
	return e.Cause
}

func New(status int, code, detail string) *AppError {
	return &AppError{
		Status: status,
		Code:   code,
		Title:  http.StatusText(status),
		Detail: detail,
	}
}

func BadRequest(code, detail string) *AppError {
	return New(http.StatusBadRequest, code, detail)
}

func Validation(detail string, fieldErrors map[string]string) *AppError {
	return &AppError{
		Status:      http.StatusBadRequest,
		Code:        "VALIDATION_ERROR",
		Title:       http.StatusText(http.StatusBadRequest),
		Detail:      detail,
		FieldErrors: fieldErrors,
	}
}

func Unauthorized(code, detail string) *AppError {
	return New(http.StatusUnauthorized, code, detail)
}

func Forbidden(code, detail string) *AppError {
	return New(http.StatusForbidden, code, detail)
}

func NotFound(code, detail string) *AppError {
	return New(http.StatusNotFound, code, detail)
}

func Conflict(code, detail string) *AppError {
	return New(http.StatusConflict, code, detail)
}

func Unprocessable(code, detail string) *AppError {
	return New(http.StatusUnprocessableEntity, code, detail)
}

func RateLimited(detail string) *AppError {
	return New(http.StatusTooManyRequests, "RATE_LIMITED", detail)
}

func ServiceUnavailable(code, detail string) *AppError {
	return New(http.StatusServiceUnavailable, code, detail)
}

func Internal(cause error) *AppError {
	return &AppError{
		Status: http.StatusInternalServerError,
		Code:   "INTERNAL_ERROR",
		Title:  http.StatusText(http.StatusInternalServerError),
		Detail: "An unexpected internal error occurred.",
		Cause:  cause,
	}
}

// Write serializes an error as RFC 9457 application/problem+json.
func Write(w http.ResponseWriter, r *http.Request, err error) {
	var appErr *AppError
	if !errors.As(err, &appErr) {
		appErr = Internal(err)
	}

	status := appErr.Status
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	if status >= 500 && appErr.Cause != nil {
		slog.Error("http_internal_error",
			slog.Int("status", status),
			slog.String("code", appErr.Code),
			slog.String("trace_id", TraceIDFromContext(r.Context())),
			slog.Any("error", appErr.Cause),
		)
	}
	title := appErr.Title
	if title == "" {
		title = http.StatusText(status)
	}

	body := Detail{
		Type:        "about:blank",
		Title:       title,
		Status:      status,
		Detail:      appErr.Detail,
		Code:        appErr.Code,
		FieldErrors: appErr.FieldErrors,
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		TraceID:     TraceIDFromContext(r.Context()),
		Extensions:  appErr.Extensions,
	}

	raw, marshalErr := json.Marshal(body)
	if marshalErr != nil {
		http.Error(w, `{"status":500,"code":"INTERNAL_ERROR","detail":"Failed to serialize error"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

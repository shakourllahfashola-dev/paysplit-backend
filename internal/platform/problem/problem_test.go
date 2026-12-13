package problem

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteRFC9457ProblemDetail(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/split-rules", nil)
	req = req.WithContext(WithTraceID(req.Context(), "trace-123"))
	rec := httptest.NewRecorder()

	err := Validation("Validation failed", map[string]string{
		"email": "Enter a valid email address",
	})
	err.Extensions = map[string]any{"extra": "value"}

	Write(rec, req, err)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("expected application/problem+json, got %s", ct)
	}

	var decoded map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid json response: %v", err)
	}
	if decoded["code"] != "VALIDATION_ERROR" {
		t.Fatalf("expected code VALIDATION_ERROR, got %v", decoded["code"])
	}
	if decoded["traceId"] != "trace-123" {
		t.Fatalf("expected traceId trace-123, got %v", decoded["traceId"])
	}
	if decoded["extra"] != "value" {
		t.Fatalf("expected extension field extra=value, got %v", decoded["extra"])
	}
}

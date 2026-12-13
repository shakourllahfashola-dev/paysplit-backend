package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
)

type stubPinger struct {
	err error
}

func (s stubPinger) Ping(_ context.Context) error {
	return s.err
}

func TestSystemHealthEndpoint(t *testing.T) {
	router := NewRouter(RouterOptions{
		Config:   config.Config{CORSAllowedOrigins: []string{"http://localhost:3000"}},
		DBPinger: stubPinger{},
		Version:  "0.1.0-phase1",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/health", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	if rec.Header().Get("X-Request-Id") == "" {
		t.Fatal("expected X-Request-Id header")
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body["status"] != "UP" || body["database"] != "UP" {
		t.Fatalf("unexpected health body: %+v", body)
	}
}

func TestSystemHealthReturns503WhenDBDown(t *testing.T) {
	router := NewRouter(RouterOptions{
		Config:   config.Config{},
		DBPinger: stubPinger{err: errors.New("connection refused")},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/health", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 Service Unavailable, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("expected application/problem+json, got %s", ct)
	}
}

func TestNotFoundReturnsRFC9457(t *testing.T) {
	router := NewRouter(RouterOptions{Config: config.Config{}})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/does-not-exist", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("expected application/problem+json, got %s", ct)
	}
}

func TestDecodeJSONRejectsUnknownFields(t *testing.T) {
	type sample struct {
		Name string `json:"name"`
	}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"Ada","extra":true}`))
	rec := httptest.NewRecorder()
	if _, err := DecodeJSON[sample](rec, req); err == nil {
		t.Fatal("expected error for unknown JSON field")
	}
}

package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
)

const maxJSONBodyBytes int64 = 1 << 20 // 1 MiB

// WriteJSON encodes payload as JSON with the given HTTP status code.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, `{"status":500,"code":"INTERNAL_ERROR","detail":"Failed to serialize response"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

// DecodeJSON decodes a bounded JSON request body while rejecting unknown fields and trailing data.
func DecodeJSON[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var out T
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(&out); err != nil {
		return out, problem.BadRequest("MALFORMED_REQUEST", "Request body must be valid JSON matching the API schema.")
	}

	// Ensure no trailing JSON tokens exist after the root object.
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return out, problem.BadRequest("MALFORMED_REQUEST", "Request body must contain a single JSON payload.")
	}
	return out, nil
}

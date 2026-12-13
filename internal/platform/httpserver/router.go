package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/docs"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
)

// DBPinger verifies live PostgreSQL pool health.
type DBPinger interface {
	Ping(ctx context.Context) error
}

// RouterOptions configures the root HTTP router.
type RouterOptions struct {
	Config   config.Config
	Logger   *slog.Logger
	DBPinger DBPinger
	Version  string
	MountV1  func(r chi.Router)
}

type healthResponse struct {
	Status    string `json:"status"`
	Service   string `json:"service"`
	Version   string `json:"version,omitempty"`
	Database  string `json:"database,omitempty"`
	Timestamp string `json:"timestamp"`
}

// NewRouter constructs the root chi HTTP router with global middleware and health probes.
func NewRouter(opts RouterOptions) http.Handler {
	r := chi.NewRouter()
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	r.Use(TraceIDMiddleware)
	r.Use(RecoverMiddleware(logger))
	r.Use(SecurityHeadersMiddleware)
	r.Use(CORSMiddleware(opts.Config.CORSAllowedOrigins))
	r.Use(LoggingMiddleware(logger))

	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		problem.Write(w, req, problem.NotFound("NOT_FOUND", "The requested endpoint does not exist."))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		problem.Write(w, req, problem.New(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "HTTP method not allowed for this route."))
	})

	livenessHandler := func(w http.ResponseWriter, _ *http.Request) {
		WriteJSON(w, http.StatusOK, healthResponse{
			Status:    "UP",
			Service:   "paysplit-backend",
			Version:   opts.Version,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		})
	}

	systemHealthHandler := func(w http.ResponseWriter, req *http.Request) {
		dbStatus := "NOT_CONFIGURED"
		if opts.DBPinger != nil {
			pingCtx, cancel := context.WithTimeout(req.Context(), 2*time.Second)
			defer cancel()
			if err := opts.DBPinger.Ping(pingCtx); err != nil {
				problem.Write(w, req, problem.ServiceUnavailable("DATABASE_UNAVAILABLE", "Database connectivity check failed."))
				return
			}
			dbStatus = "UP"
		}

		WriteJSON(w, http.StatusOK, healthResponse{
			Status:    "UP",
			Service:   "paysplit-backend",
			Version:   opts.Version,
			Database:  dbStatus,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		})
	}

	r.Get("/healthz", livenessHandler)
	r.Get("/readyz", systemHealthHandler)
	r.Get("/api/v1/system/health", systemHealthHandler)
	r.Get("/openapi.yaml", func(w http.ResponseWriter, req *http.Request) {
		raw, err := docs.FS.ReadFile("openapi.yaml")
		if err != nil {
			problem.Write(w, req, problem.NotFound("OPENAPI_NOT_FOUND", "OpenAPI specification is unavailable."))
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	})

	if opts.MountV1 != nil {
		r.Route("/api/v1", opts.MountV1)
	}

	return r
}

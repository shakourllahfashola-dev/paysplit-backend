package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/migrations"
)

const serviceVersion = "0.1.0-phase1"

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed_to_load_config", slog.Any("error", err))
		os.Exit(1)
	}

	logger := buildLogger(cfg)
	slog.SetDefault(logger)

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.NewPool(rootCtx, cfg)
	if err != nil {
		logger.Error("database_connection_failed", slog.Any("error", err))
		os.Exit(1)
	}
	defer pool.Close()

	if cfg.AutoMigrate {
		migrator := db.NewMigrator(pool, migrations.FS)
		applied, err := migrator.Up(rootCtx)
		if err != nil {
			logger.Error("database_migration_failed", slog.Any("error", err))
			os.Exit(1)
		}
		logger.Info("database_migrations_ready", slog.Int("applied_count", applied))
	}

	router := httpserver.NewRouter(httpserver.RouterOptions{
		Config:   cfg,
		Logger:   logger,
		DBPinger: pool,
		Version:  serviceVersion,
	})

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           router,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("http_server_starting",
			slog.Int("port", cfg.Port),
			slog.String("env", cfg.AppEnv),
			slog.String("version", serviceVersion),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-rootCtx.Done():
		logger.Info("shutdown_signal_received")
	case err := <-errCh:
		if err != nil {
			logger.Error("http_server_error", slog.Any("error", err))
			os.Exit(1)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful_shutdown_failed", slog.Any("error", err))
		os.Exit(1)
	}
	logger.Info("http_server_stopped")
}

func buildLogger(cfg config.Config) *slog.Logger {
	var level slog.Level
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: level}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

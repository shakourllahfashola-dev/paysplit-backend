package scheduler

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Job struct {
	Name     string
	LockID   int64
	Interval time.Duration
	Run      func(ctx context.Context) error
}

// Runner coordinates periodic background jobs across replicas using PostgreSQL session advisory locks.
type Runner struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	jobs   []Job
}

func NewRunner(pool *pgxpool.Pool, logger *slog.Logger, jobs ...Job) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{
		pool:   pool,
		logger: logger,
		jobs:   jobs,
	}
}

func (r *Runner) Start(ctx context.Context) {
	if r.pool == nil || len(r.jobs) == 0 {
		return
	}

	var wg sync.WaitGroup
	for _, job := range r.jobs {
		j := job
		if j.Interval <= 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(j.Interval)
			defer ticker.Stop()

			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					r.runWithAdvisoryLock(ctx, j)
				}
			}
		}()
	}

	go func() {
		<-ctx.Done()
		wg.Wait()
	}()
}

func (r *Runner) runWithAdvisoryLock(ctx context.Context, j Job) {
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		r.logger.Warn("scheduler_acquire_conn_failed", slog.String("job", j.Name), slog.Any("error", err))
		return
	}
	defer conn.Release()

	var acquired bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", j.LockID).Scan(&acquired); err != nil {
		r.logger.Warn("scheduler_advisory_lock_error", slog.String("job", j.Name), slog.Any("error", err))
		return
	}
	if !acquired {
		return
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", j.LockID)
	}()

	jobCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	if err := j.Run(jobCtx); err != nil {
		r.logger.Error("scheduler_job_failed", slog.String("job", j.Name), slog.Any("error", err))
	}
}

// Package worker provides a River-based job processing framework.
// Modules register job workers and periodic jobs on the shared Registry
// (accessible via app.Deps.Jobs). River migrations run in both modes.
// Job processing starts only in worker mode when jobs are registered.
package worker

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/riverqueue/river/rivertype"
	"github.com/robfig/cron/v3"
)

// Config configures the River client.
type Config struct {
	// Queues maps queue names to their max worker count.
	// Defaults to river.QueueDefault with 10 max workers.
	Queues map[string]river.QueueConfig
	// ShutdownTimeout is how long to wait for running jobs before hard stop.
	// Defaults to 30s.
	ShutdownTimeout time.Duration
	// Logger is used by River's internal logging.
	Logger *slog.Logger
}

func (c *Config) withDefaults() {
	if c.Queues == nil {
		c.Queues = map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 10},
		}
	}
	if c.ShutdownTimeout == 0 {
		c.ShutdownTimeout = 30 * time.Second
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
}

// Registry collects worker and periodic job registrations before the River
// client is built. After Build (called by main.go after module registration),
// it provides Insert/InsertTx for enqueuing jobs.
type Registry struct {
	workers      *river.Workers
	periodicJobs []*river.PeriodicJob
	client       *river.Client[pgx.Tx]
	pool         *pgxpool.Pool
	config       *Config
	driver       *riverpgxv5.Driver
	ready        atomic.Bool
}

// NewRegistry returns a Registry ready to collect registrations.
func NewRegistry() *Registry {
	return &Registry{}
}

// RegisterWorker registers a typed job worker before Build.
func RegisterWorker[T river.JobArgs](r *Registry, jobWorker river.Worker[T]) {
	if r.workers == nil {
		r.workers = river.NewWorkers()
	}
	river.AddWorker(r.workers, jobWorker)
}

// RegisterPeriodic registers a periodic job.
func (r *Registry) RegisterPeriodic(job *river.PeriodicJob) {
	r.periodicJobs = append(r.periodicJobs, job)
}

// Build runs River migrations and creates the River client with all
// registered workers and periodic jobs. Call exactly once, after all
// modules have registered.
func (r *Registry) Build(ctx context.Context, pool *pgxpool.Pool, cfg *Config) error {
	cfg.withDefaults()
	r.pool = pool
	r.config = cfg

	driver := riverpgxv5.New(pool)
	r.driver = driver

	// Run River schema migrations (idempotent).
	if err := r.migrate(ctx); err != nil {
		return fmt.Errorf("worker migrate: %w", err)
	}

	workers := r.workers
	if workers == nil {
		// Keep River's unregistered-job validation for inserts in API mode.
		workers = river.NewWorkers()
	}
	client, err := river.NewClient(driver, &river.Config{
		Queues:       cfg.Queues,
		Workers:      workers,
		PeriodicJobs: r.periodicJobs,
		Logger:       cfg.Logger,
	})
	if err != nil {
		return fmt.Errorf("river client: %w", err)
	}
	r.client = client
	return nil
}

// Start runs until ctx is cancelled, starting River only when jobs are registered.
func (r *Registry) Start(ctx context.Context) error {
	if r.client == nil {
		return fmt.Errorf("worker: Build must be called before Start")
	}
	if r.workers == nil && len(r.periodicJobs) == 0 {
		r.config.Logger.Info("no jobs registered; River not started")
	} else {
		r.config.Logger.Info("worker starting")
		if err := r.client.Start(ctx); err != nil {
			return fmt.Errorf("river: %w", err)
		}
	}
	r.ready.Store(true)
	defer r.ready.Store(false)
	<-ctx.Done()
	return nil
}

// Ready reports whether the runner is active, including when there are no jobs.
func (r *Registry) Ready() bool { return r.ready.Load() }

// Insert inserts a job. Safe to call from any goroutine after Build.
func (r *Registry) Insert(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	if r.client == nil {
		return nil, fmt.Errorf("worker not built")
	}
	return r.client.Insert(ctx, args, opts)
}

// InsertTx inserts a job within a transaction.
func (r *Registry) InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	if r.client == nil {
		return nil, fmt.Errorf("worker not built")
	}
	return r.client.InsertTx(ctx, tx, args, opts)
}

// Client returns the underlying River client for advanced use.
func (r *Registry) Client() *river.Client[pgx.Tx] { return r.client }

func (r *Registry) migrate(ctx context.Context) error {
	migrator, err := rivermigrate.New(r.driver, nil)
	if err != nil {
		return err
	}
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	return err
}

// CronSchedule wraps a cron expression as a River PeriodicSchedule.
type CronSchedule struct {
	s cron.Schedule
}

// MustCronSchedule parses expr and returns a PeriodicSchedule. Panics if the
// expression is invalid (callers should only use literal strings).
func MustCronSchedule(expr string) river.PeriodicSchedule {
	s, err := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor).Parse(expr)
	if err != nil {
		panic(fmt.Sprintf("invalid cron expression %q: %v", expr, err))
	}
	return &CronSchedule{s: s}
}

func (cs *CronSchedule) Next(t time.Time) time.Time {
	return cs.s.Next(t)
}

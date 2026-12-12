package workermodule

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
	"github.com/riverqueue/river"
)

// schemaPool returns a pool bound to a schema of its own, dropped with the test.
func schemaPool(t *testing.T, name string) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("%s_%d", name, time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// lockedBuffer collects log output written by River's goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type pingArgs struct{}

func (pingArgs) Kind() string { return "workermodule.ping" }

type pingWorker struct {
	river.WorkerDefaults[pingArgs]
	runs *atomic.Int64
}

func (w *pingWorker) Work(context.Context, *river.Job[pingArgs]) error {
	w.runs.Add(1)
	return nil
}

// With a job registered, worker mode starts River and runs it; this is what approval expiry relies on.
func TestWorkerStartsRiverWhenJobsAreRegistered(t *testing.T) {
	ctx := t.Context()
	pool := schemaPool(t, "harness_worker_jobs")
	var runs atomic.Int64
	var logs lockedBuffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	jobs := worker.NewRegistry()
	worker.RegisterWorker(jobs, &pingWorker{runs: &runs})
	deps := app.Deps{Mode: "worker", DB: &database.Database{Pool: pool}, Jobs: jobs, Logger: logger}
	registry := app.NewRegistry(deps)
	if err := registry.Register(ctx, deps, []app.Module{Module{}}); err != nil {
		t.Fatal(err)
	}
	if err := jobs.Build(ctx, pool, &worker.Config{Logger: logger}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- registry.RunWorkers(runCtx) }()

	handler := registry.Handler("worker")
	ready := func() bool {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/readyz", nil))
		return w.Code == http.StatusOK
	}
	deadline := time.Now().Add(10 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("worker never became ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := jobs.Insert(ctx, pingArgs{}, nil); err != nil {
		t.Fatal(err)
	}
	for runs.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the job never ran; logs: %s", logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if strings.Contains(logs.String(), "River not started") {
		t.Fatalf("River must start when jobs are registered: %s", logs.String())
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not shut down")
	}
}

func TestWorkerWithoutJobs(t *testing.T) {
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("harness_worker_empty_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	jobs := worker.NewRegistry()
	deps := app.Deps{Mode: "worker", DB: &database.Database{Pool: pool}, Jobs: jobs, Logger: logger}
	registry := app.NewRegistry(deps)
	if err := registry.Register(ctx, deps, []app.Module{Module{}}); err != nil {
		t.Fatal(err)
	}
	if err := jobs.Build(ctx, pool, &worker.Config{Logger: logger}); err != nil {
		t.Fatal(err)
	}

	handler := registry.Handler("worker")
	probe := func(path string) int {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
		return w.Code
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- registry.RunWorkers(runCtx) }()

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for probe("/readyz") != http.StatusOK {
		select {
		case err := <-done:
			t.Fatalf("worker exited before becoming ready: %v", err)
		case <-deadline.C:
			t.Fatal("worker never became ready")
		case <-ticker.C:
		}
	}
	if status := probe("/healthz"); status != http.StatusOK {
		t.Fatalf("health probe returned %d", status)
	}
	select {
	case err := <-done:
		t.Fatalf("worker exited before shutdown: %v", err)
	default:
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("worker shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not shut down")
	}
	if count := strings.Count(logs.String(), `level=INFO msg="no jobs registered; River not started"`); count != 1 {
		t.Fatalf("expected one idle-worker info log, got %d", count)
	}
}

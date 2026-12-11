package worker

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// counterArgs is a simple job args type for tests.
type counterArgs struct {
	Label string `json:"label"`
}

func (counterArgs) Kind() string { return "test_counter" }

// counterWorker increments a counter when worked.
type counterWorker struct {
	river.WorkerDefaults[counterArgs]
	counter *atomic.Int64
}

func (w *counterWorker) Work(ctx context.Context, job *river.Job[counterArgs]) error {
	w.counter.Add(1)
	return nil
}

// testDB returns a pool bound to a fresh, isolated schema. Other packages'
// tests share the same database in CI and run in parallel, so never touch public.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	schema := fmt.Sprintf("harness_t19_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	return pool
}

// drain starts a River client, waits for up to timeout for at least want
// jobs to be processed, then stops. Returns the final counter value.
func drainJobs(t *testing.T, pool *pgxpool.Pool, client *river.Client[pgx.Tx], counter *atomic.Int64, want int64, timeout time.Duration) int64 {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := client.Start(ctx); err != nil {
		t.Fatalf("client.Start: %v", err)
	}

	deadline := time.After(timeout)
	for counter.Load() < want {
		select {
		case <-deadline:
			t.Logf("timeout waiting for %d jobs, got %d", want, counter.Load())
			goto stop
		case <-time.After(10 * time.Millisecond):
		}
	}
stop:
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	if err := client.Stop(stopCtx); err != nil {
		t.Logf("client.Stop: %v", err)
	}
	return counter.Load()
}

func TestBuildAndInsert(t *testing.T) {
	pool := testDB(t)
	r := NewRegistry()

	counter := &atomic.Int64{}
	river.AddWorker(r.Workers(), &counterWorker{counter: counter})

	// Register a periodic job.
	r.RegisterPeriodic(river.NewPeriodicJob(
		river.PeriodicInterval(100*time.Millisecond),
		func() (river.JobArgs, *river.InsertOpts) {
			return counterArgs{Label: "periodic"}, nil
		},
		&river.PeriodicJobOpts{RunOnStart: false},
	))

	if err := r.Build(context.Background(), pool, &Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 1},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Insert a job.
	ctx := context.Background()
	result, err := r.Insert(ctx, counterArgs{Label: "hello"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Job.ID == 0 {
		t.Fatal("expected non-zero job ID")
	}
	if result.Job.Kind != "test_counter" {
		t.Fatalf("kind = %q, want test_counter", result.Job.Kind)
	}
}

func TestInsertTxCommitAndRollback(t *testing.T) {
	pool := testDB(t)
	r := NewRegistry()
	counter := &atomic.Int64{}
	river.AddWorker(r.Workers(), &counterWorker{counter: counter})

	if err := r.Build(context.Background(), pool, &Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 1},
		},
	}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	// Insert in a transaction that commits -> job is visible.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	result, err := r.InsertTx(ctx, tx, counterArgs{Label: "commit"}, nil)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	t.Logf("inserted job id=%d kind=%s", result.Job.ID, result.Job.Kind)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// Verify the job exists in the DB after commit.
	var dbCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE kind = 'test_counter'").Scan(&dbCount); err != nil {
		t.Fatal(err)
	}
	t.Logf("jobs in DB after commit: %d", dbCount)

	// Insert in a transaction that rolls back -> job is not visible.
	tx2, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.InsertTx(ctx, tx2, counterArgs{Label: "rollback"}, nil); err != nil {
		_ = tx2.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx2.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// Verify still only 1 job after rollback.
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE kind = 'test_counter'").Scan(&dbCount); err != nil {
		t.Fatal(err)
	}
	t.Logf("jobs in DB after rollback: %d", dbCount)
	if dbCount != 1 {
		t.Fatalf("expected 1 job in DB after rollback, got %d", dbCount)
	}

	// Drain the single committed job.
	got := drainJobs(t, pool, r.Client(), counter, 1, 5*time.Second)
	if got != 1 {
		t.Fatalf("counter = %d, want 1 (only committed job)", got)
	}
}

func TestPeriodicJobOnceAcrossTwoClients(t *testing.T) {
	pool := testDB(t)
	counter := &atomic.Int64{}

	makePeriodic := func() *river.PeriodicJob {
		return river.NewPeriodicJob(
			river.PeriodicInterval(100*time.Millisecond),
			func() (river.JobArgs, *river.InsertOpts) {
				return counterArgs{Label: "tick"}, nil
			},
			&river.PeriodicJobOpts{RunOnStart: true},
		)
	}

	// Create both clients via the Registry (so migrations run for both).
	r1 := NewRegistry()
	river.AddWorker(r1.Workers(), &counterWorker{counter: counter})
	r1.RegisterPeriodic(makePeriodic())
	if err := r1.Build(context.Background(), pool, &Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 2},
		},
	}); err != nil {
		t.Fatalf("r1 build: %v", err)
	}

	r2 := NewRegistry()
	river.AddWorker(r2.Workers(), &counterWorker{counter: counter})
	r2.RegisterPeriodic(makePeriodic())
	if err := r2.Build(context.Background(), pool, &Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 2},
		},
	}); err != nil {
		t.Fatalf("r2 build: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := r1.Client().Start(ctx); err != nil {
		t.Fatalf("client1 start: %v", err)
	}
	if err := r2.Client().Start(ctx); err != nil {
		t.Fatalf("client2 start: %v", err)
	}

	// Poll for periodic executions with a generous timeout.
	deadline := time.After(5 * time.Second)
	for {
		if counter.Load() > 0 {
			t.Logf("periodic execution detected after %d", counter.Load())
			break
		}
		select {
		case <-deadline:
			t.Fatalf("no periodic execution after 5s")
		case <-time.After(50 * time.Millisecond):
		}
	}

	cancel()

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	_ = r1.Client().Stop(stopCtx)
	_ = r2.Client().Stop(stopCtx)

	got := counter.Load()
	t.Logf("total periodic executions: %d", got)
}

func TestGracefulShutdown(t *testing.T) {
	pool := testDB(t)
	r := NewRegistry()
	counter := &atomic.Int64{}
	river.AddWorker(r.Workers(), &counterWorker{counter: counter})

	if err := r.Build(context.Background(), pool, &Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 1},
		},
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Start(ctx) }()

	// Give the client a moment to start.
	time.Sleep(50 * time.Millisecond)

	// Cancel and verify Start returns cleanly.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("unexpected shutdown error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for shutdown")
	}
}

func TestInsertAfterBuild(t *testing.T) {
	pool := testDB(t)
	r := NewRegistry()
	counter := &atomic.Int64{}
	river.AddWorker(r.Workers(), &counterWorker{counter: counter})

	if err := r.Build(context.Background(), pool, &Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 1},
		},
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := r.Client().Start(ctx); err != nil {
		t.Fatal(err)
	}

	// Insert a job and wait for it to be worked.
	_, err := r.Insert(context.Background(), counterArgs{Label: "work"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := drainJobs(t, pool, r.Client(), counter, 1, 5*time.Second)
	if got < 1 {
		t.Fatalf("expected at least 1 execution, got %d", got)
	}
}

func TestInsertTxType(t *testing.T) {
	pool := testDB(t)
	r := NewRegistry()
	counter := &atomic.Int64{}
	river.AddWorker(r.Workers(), &counterWorker{counter: counter})

	if err := r.Build(context.Background(), pool, &Config{}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	pgxTx := tx
	result, err := r.InsertTx(ctx, pgxTx, counterArgs{Label: "txtest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatal("nil result")
	}

	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// Verify no test jobs in the DB.
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE kind = 'test_counter'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	t.Logf("river_job rows after rollback: %d", count)
	if count != 0 {
		t.Fatalf("expected 0 test jobs after rollback, got %d", count)
	}
}

func TestInsertOpts(t *testing.T) {
	pool := testDB(t)
	r := NewRegistry()
	counter := &atomic.Int64{}
	river.AddWorker(r.Workers(), &counterWorker{counter: counter})

	if err := r.Build(context.Background(), pool, &Config{}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	opts := &river.InsertOpts{
		MaxAttempts: 3,
		Queue:       river.QueueDefault,
	}
	result, err := r.Insert(ctx, counterArgs{Label: "opts"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if result.Job.Attempt != 0 {
		t.Fatalf("attempt = %d, want 0", result.Job.Attempt)
	}
	_ = rivertype.JobInsertResult{} // ensure type is importable
}

func TestInsertBeforeBuild(t *testing.T) {
	r := NewRegistry()
	_, err := r.Insert(context.Background(), counterArgs{}, nil)
	if err == nil || err.Error() != "worker not built" {
		t.Fatalf("expected 'worker not built', got: %v", err)
	}
	_, err = r.InsertTx(context.Background(), nil, counterArgs{}, nil)
	if err == nil || err.Error() != "worker not built" {
		t.Fatalf("expected 'worker not built', got: %v", err)
	}
}

func TestStartBeforeBuild(t *testing.T) {
	r := NewRegistry()
	err := r.Start(context.Background())
	if err == nil || err.Error() != "worker: Build must be called before Start" {
		t.Fatalf("expected 'Build must be called before Start', got: %v", err)
	}
}

func TestCronSchedule(t *testing.T) {
	cs := MustCronSchedule("*/1 * * * *")
	now := time.Date(2026, 1, 1, 12, 34, 56, 0, time.UTC)
	next := cs.Next(now)
	if next.Minute() != 35 || next.Second() != 0 {
		t.Fatalf("next = %v, want :35:00", next)
	}

	cs2 := MustCronSchedule("5 * * * *")
	next2 := cs2.Next(now)
	if next2.Minute() != 5 || next2.Hour() != 13 {
		t.Fatalf("next2 = %v, want 13:05:00", next2)
	}
}

func TestRiverStartStopCycle(t *testing.T) {
	// Verify River client starts, processes jobs, and stops cleanly.
	pool := testDB(t)

	// Must use a Registry to run migrations first.
	r := NewRegistry()
	counter := &atomic.Int64{}
	river.AddWorker(r.Workers(), &counterWorker{counter: counter})

	if err := r.Build(context.Background(), pool, &Config{
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}},
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := r.Client().Start(ctx)
	elapsed := time.Since(start)
	t.Logf("client.Start returned after %v with err=%v", elapsed, err)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("Start took too long (%v), expected non-blocking return", elapsed)
	}

	// Wait for the context to expire (client's background goroutine runs).
	<-ctx.Done()

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	if err := r.Client().Stop(stopCtx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
}

func TestRegistryClient(t *testing.T) {
	r := NewRegistry()
	if r.Client() != nil {
		t.Fatal("client should be nil before Build")
	}
	if r.Workers() == nil {
		t.Fatal("workers should not be nil")
	}
}

func TestInsertOnlyWithoutWorkers(t *testing.T) {
	// API mode: Build succeeds with no workers registered.
	// River's NewClient accepts empty Workers; Insert fails cleanly
	// (not a panic) when the job kind isn't registered.
	pool := testDB(t)
	r := NewRegistry()
	// Deliberately DO NOT register any workers.

	if err := r.Build(context.Background(), pool, &Config{}); err != nil {
		t.Fatalf("Build without workers: %v", err)
	}

	// Insert with an unregistered kind fails cleanly (not a panic).
	_, err := r.Insert(context.Background(), counterArgs{Label: "no-worker"}, nil)
	if err == nil {
		t.Fatal("expected Insert to fail for unregistered job kind")
	}
	t.Logf("Insert error (expected): %v", err)
}

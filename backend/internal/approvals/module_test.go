package approvals

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

// A worker process starts River because the expiry job is registered, and the periodic sweep expires a due
// approval end to end (River, the database transition, the message to Kagent).
func TestWorkerExpiresApprovalsThroughRiver(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.TTL = time.Hour })
	toolPause(e)
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	if _, err := e.pool.Exec(context.Background(), `UPDATE approvals SET expires_at=now()-interval '1 minute' WHERE id=$1`, ap.ID); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	jobs := worker.NewRegistry()
	deps := app.Deps{Mode: "worker", DB: &database.Database{Pool: e.pool}, Jobs: jobs, Logger: logger}
	module := NewModule(WithResponder(func() Responder { return e.tracker }))
	registry := app.NewRegistry(deps)
	if err := module.Register(ctx, deps, registry); err != nil {
		t.Fatal(err)
	}
	// The module watches the tracker through the observer it exposes.
	e.tracker.AddObserver(module)
	registry.Worker(func(ctx context.Context) error { return jobs.Start(ctx) })
	if err := jobs.Build(ctx, e.pool, &worker.Config{Logger: logger}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- registry.RunWorkers(ctx) }()

	eventually(t, "the periodic job to expire the approval", func() bool { return e.state(ap.ID) == "EXPIRED" })
	eventually(t, "the rejection to reach the agent", func() bool { return len(e.k.resumes(t)) == 1 })
	eventually(t, "the task to complete", func() bool { return e.taskState(thread, "task-a", owner) == "COMPLETED" })
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not stop")
	}
}

func TestRejectsAnInvalidTTL(t *testing.T) {
	t.Setenv("HARNESS_APPROVAL_TTL", "soon")
	deps := app.Deps{Mode: "worker", Jobs: worker.NewRegistry(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := NewModule().Register(context.Background(), deps, nil); err == nil {
		t.Fatal("an unparsable TTL must fail startup")
	}
}

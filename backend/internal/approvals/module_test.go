package approvals

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	a2ahttp "github.com/mirceanton/a2a-harness/backend/internal/a2a"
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

// WithNotifier reaches the service the module registers: a new pause notifies through it.
func TestWithNotifierReachesApprovalCreation(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	n := &notifier{}
	module := NewModule(WithNotifier(n))
	deps := app.Deps{Mode: "worker", DB: &database.Database{Pool: e.pool}, Jobs: worker.NewRegistry(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := module.Register(context.Background(), deps, app.NewRegistry(deps)); err != nil {
		t.Fatal(err)
	}
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	e.pause(owner, thread, "gitops-fixer") // the env's service observes this pause
	// A second pause of the same task (a new fingerprint) goes through the module's service only.
	module.TaskUpdated(context.Background(), a2ahttp.TaskInfo{Owner: owner, Thread: thread, TaskID: "task-a", ContextID: "ctx-a",
		State: a2a.TaskStateInputRequired, Pause: &a2ahttp.Pause{Kind: harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL,
			Tools: []*harnessv1.ApprovalTool{{Id: "second-pause", Name: "utils_calculate"}}}})
	got := n.all()
	if len(got) != 1 || got[0].owner != owner || got[0].thread != thread || got[0].title != "utils_calculate" {
		t.Fatalf("notifications = %+v", got)
	}
}

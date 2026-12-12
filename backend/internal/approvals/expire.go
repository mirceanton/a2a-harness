package approvals

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

// SweepInterval is how often the expiry job looks for approvals past their time. Expiry is a periodic sweep
// rather than one job scheduled per approval: a changed TTL needs no rescheduling, nothing is left to cancel
// when the owner decides first, and a minute of lateness on a 24 hour wait does not matter. River runs a
// periodic job once across all replicas; the database transition keeps even a double run harmless.
const SweepInterval = time.Minute

const sweepBatch = 100

// ExpireArgs is the periodic expiry job.
type ExpireArgs struct{}

func (ExpireArgs) Kind() string { return "approvals.expire" }

// ExpireWorker expires due approvals.
type ExpireWorker struct {
	river.WorkerDefaults[ExpireArgs]
	svc *Service
}

// Work expires up to a batch of due approvals; failures on single approvals are retried by the next sweep.
func (w *ExpireWorker) Work(ctx context.Context, _ *river.Job[ExpireArgs]) error {
	_, err := w.svc.ExpireDue(ctx, sweepBatch)
	return err
}

func expirePeriodic() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(SweepInterval),
		func() (river.JobArgs, *river.InsertOpts) { return ExpireArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

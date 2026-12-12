package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/riverqueue/river"

	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

const (
	// ScheduleInterval is how often the scheduler looks for fire times that have come due.
	ScheduleInterval = 15 * time.Second
	// catchUp is how far back a fire time is still honoured, so a restart or a leader change does not lose a run.
	// Older ones are skipped: a daily report arriving a day late is worse than none.
	catchUp = 10 * time.Minute
	// maxFirePerTick bounds a runaway schedule (every minute after a long outage).
	maxFirePerTick = 20
)

// ScheduleArgs is the periodic scheduling job.
type ScheduleArgs struct{}

func (ScheduleArgs) Kind() string { return "automations.schedule" }

// ScheduleWorker starts the runs of cron automations whose fire time has come.
//
// Exactly-once rests on two layers. River enqueues a periodic job from the elected leader only, so normally one
// replica ticks. If two ever tick together (a leader change, a slow tick), both compute the same fire times and
// the runs table's UNIQUE(automation_id, trigger_key) lets only the first insert through; the key is the fire time.
// Automations are read from the database on every tick, so creating, editing, pausing and deleting take effect
// without a restart.
type ScheduleWorker struct {
	river.WorkerDefaults[ScheduleArgs]
	svc *Service
}

func (w *ScheduleWorker) Work(ctx context.Context, _ *river.Job[ScheduleArgs]) error {
	return w.svc.Tick(ctx)
}

func schedulePeriodic(every time.Duration) *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(every),
		func() (river.JobArgs, *river.InsertOpts) { return ScheduleArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// Tick starts the runs due at the current time.
func (s *Service) Tick(ctx context.Context) error {
	autos, err := s.q.ListScheduledAutomations(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range autos {
		if err := s.fire(ctx, a); err != nil {
			s.cfg.Logger.Error("schedule automation", "automation", fromPG(a.ID), "error", err)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// fire starts a run for every fire time in (max(now-catchUp, updated_at), now]. An automation that was just
// created, edited or resumed does not start with a backlog.
func (s *Service) fire(ctx context.Context, a db.Automation) error {
	sched, loc, err := schedule(a.CronExpression.String, a.TimeZone.String)
	if err != nil {
		return err // stored expressions were validated; this means the time zone database changed
	}
	now := s.cfg.Now()
	from := now.Add(-catchUp)
	if a.UpdatedAt.Time.After(from) {
		from = a.UpdatedAt.Time
	}
	for i, at := 0, sched.Next(from); !at.After(now) && i < maxFirePerTick; i, at = i+1, sched.Next(at) {
		payload, err := cronPayload(a, at)
		if err != nil {
			return err
		}
		desc := "Schedule " + at.In(loc).Format("2006-01-02 15:04 MST")
		if _, _, err := s.trigger(ctx, a, at.UTC().Format(time.RFC3339), desc, payload); err != nil {
			return fmt.Errorf("start run for %s: %w", at.UTC().Format(time.RFC3339), err)
		}
	}
	return nil
}

// cronPayload is the data a schedule's prompt template sees.
func cronPayload(a db.Automation, at time.Time) ([]byte, error) {
	zone := a.TimeZone.String
	if zone == "" {
		zone = "UTC"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{
		"automation": a.Name, "scheduledAt": at.In(loc).Format(time.RFC3339), "scheduledDate": at.In(loc).Format("2006-01-02"),
		"scheduledTime": at.In(loc).Format("15:04"), "timeZone": zone,
	})
}

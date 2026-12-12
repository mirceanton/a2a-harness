package automations

import (
	"context"
	"testing"
	"time"

	"github.com/riverqueue/river"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

// Two River clients (two worker replicas) share one database and tick every 100 ms. The fire time is one, so the
// run is one: one row, one job executed, one message sent to the agent.
func TestCronFiresOnceAcrossTwoWorkerReplicas(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner")
	auto, _ := e.create(owner, schedule24("daily", "0 9 * * *", "UTC"))
	e.backdate(auto.Id)

	var regs []*worker.Registry
	for range 2 {
		reg := worker.NewRegistry()
		svc := e.newService(reg)
		worker.RegisterWorker(reg, &ScheduleWorker{svc: svc})
		worker.RegisterWorker(reg, &RunWorker{svc: svc})
		reg.RegisterPeriodic(schedulePeriodic(100 * time.Millisecond))
		if err := reg.Build(context.Background(), e.pool, &worker.Config{Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 5}}}); err != nil {
			t.Fatal(err)
		}
		regs = append(regs, reg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, len(regs))
	for _, reg := range regs {
		go func() {
			_ = reg.Start(ctx)
			done <- struct{}{}
		}()
	}
	defer func() {
		cancel()
		for range regs {
			<-done
		}
		for _, reg := range regs {
			_ = reg.Client().Stop(context.Background())
		}
	}()

	deadline := time.Now().Add(20 * time.Second)
	for len(e.runner.sent()) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("no run started; runs: %+v", e.runs(auto.Id))
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(2 * time.Second) // twenty more ticks on each replica

	runs := e.runs(auto.Id)
	if len(runs) != 1 || runs[0].TriggerKey != "2026-12-12T09:00:00Z" || runs[0].State != runRunning {
		t.Fatalf("runs = %+v", runs)
	}
	if sent := e.runner.sent(); len(sent) != 1 || sent[0].Text != "Report for 2026-12-12 (UTC)" || sent[0].Owner != owner.UserID {
		t.Fatalf("sent = %+v", sent)
	}
	if n := e.jobCount("automations.run"); n != 1 {
		t.Fatalf("run jobs = %d", n)
	}
}

// Replicas that tick at the same instant race on the unique trigger key; the loser starts nothing.
func TestTickIsIdempotentUnderConcurrency(t *testing.T) {
	e := newEnv(t)
	auto, _ := e.create(e.user("owner"), schedule24("daily", "0 9 * * *", "UTC"))
	e.backdate(auto.Id)
	errs := make(chan error, 8)
	for range 8 {
		go func() { errs <- e.svc.Tick(context.Background()) }()
	}
	for range 8 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if n, j := len(e.runs(auto.Id)), e.jobCount("automations.run"); n != 1 || j != 1 {
		t.Fatalf("runs = %d, jobs = %d", n, j)
	}
}

func TestScheduleIsTimeZoneAware(t *testing.T) {
	e := newEnv(t)
	auto, _ := e.create(e.user("owner"), schedule24("morning", "0 9 * * *", "Europe/Bucharest"))
	e.backdate(auto.Id)

	e.setClock(time.Date(2026, 12, 12, 9, 0, 30, 0, time.UTC)) // 11:00 in Bucharest (UTC+2): 09:00 has passed two hours ago
	if err := e.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(e.runs(auto.Id)); n != 0 {
		t.Fatalf("09:00 UTC is not 09:00 Bucharest, got %d runs", n)
	}
	e.setClock(time.Date(2026, 12, 12, 7, 0, 30, 0, time.UTC)) // 09:00 in Bucharest
	if err := e.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	runs := e.runs(auto.Id)
	if len(runs) != 1 || runs[0].TriggerKey != "2026-12-12T07:00:00Z" || runs[0].TriggerDescription != "Schedule 2026-12-12 09:00 EET" {
		t.Fatalf("runs = %+v", runs)
	}
	// In summer the same wall-clock time is one hour earlier in UTC.
	e.setClock(time.Date(2027, 7, 1, 6, 0, 30, 0, time.UTC))
	e.backdate(auto.Id)
	if err := e.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runs = e.runs(auto.Id); len(runs) != 2 || runs[1].TriggerKey != "2027-07-01T06:00:00Z" {
		t.Fatalf("summer runs = %+v", runs)
	}
}

// Edits, pauses and deletes apply on the next tick with no restart; nothing is made up for the time before.
func TestScheduleFollowsEditsPauseAndDelete(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner")
	ctx := context.Background()
	auto, _ := e.create(owner, schedule24("daily", "0 9 * * *", "UTC"))
	e.backdate(auto.Id)

	if _, err := e.svc.Pause(ctx, owner, uuidOf(t, auto.Id), true); err != nil {
		t.Fatal(err)
	}
	e.backdate(auto.Id)
	_ = e.svc.Tick(ctx)
	if n := len(e.runs(auto.Id)); n != 0 {
		t.Fatalf("a paused automation started %d runs", n)
	}

	// Resumed at 09:00:05 the 09:00 fire time that passed during the pause is not made up.
	if _, err := e.svc.Pause(ctx, owner, uuidOf(t, auto.Id), false); err != nil {
		t.Fatal(err)
	}
	_ = e.svc.Tick(ctx)
	if n := len(e.runs(auto.Id)); n != 0 {
		t.Fatalf("resume made up %d runs", n)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE automations SET updated_at=now()-interval '2 days' WHERE id=$1", auto.Id); err != nil {
		t.Fatal(err)
	}

	edited := auto
	edited.Trigger = &harnessv1.Automation_Schedule{Schedule: &harnessv1.ScheduleTrigger{Cron: "0 10 * * *", TimeZone: "UTC"}}
	if _, err := e.svc.Update(ctx, owner, edited); err != nil {
		t.Fatal(err)
	}
	e.backdate(auto.Id)
	_ = e.svc.Tick(ctx) // now 09:00:05: the edited 10:00 schedule is not due
	if n := len(e.runs(auto.Id)); n != 0 {
		t.Fatalf("the edited schedule fired at the old time: %d runs", n)
	}
	e.setClock(time.Date(2026, 12, 12, 10, 0, 5, 0, time.UTC))
	_ = e.svc.Tick(ctx)
	if n := len(e.runs(auto.Id)); n != 1 {
		t.Fatalf("edited schedule runs = %d", n)
	}

	if err := e.svc.Delete(ctx, owner, uuidOf(t, auto.Id)); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestScheduleValidation(t *testing.T) {
	for _, c := range []struct{ cron, zone string }{{"not a cron", "UTC"}, {"@every 5m", "UTC"}, {"0 9 * * *", "Mars/Olympus"}, {"", "UTC"}} {
		if _, _, err := schedule(c.cron, c.zone); err == nil {
			t.Errorf("%q in %q was accepted", c.cron, c.zone)
		}
	}
	if _, _, err := schedule("*/5 * * * *", ""); err != nil {
		t.Errorf("an empty zone means UTC: %v", err)
	}
}

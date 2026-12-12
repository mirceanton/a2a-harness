package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/github"
	"github.com/riverqueue/river"
)

// Rollout timing: an edit whose Agent generation did not move (only the prompt or a companion changed) is taken as
// applied after editGrace; a merged change that is still not Ready after failAfter is reported failed (it keeps being
// followed for a day and turns ready if it recovers).
const (
	editGrace = 5 * time.Minute
	failAfter = 30 * time.Minute
	// TrackInterval is how often changes are polled.
	TrackInterval = 30 * time.Second
)

// TrackArgs is the periodic job that follows open changes.
type TrackArgs struct{}

func (TrackArgs) Kind() string { return "agents.track" }

// TrackWorker polls GitHub and the cluster for every change still in flight.
type TrackWorker struct {
	river.WorkerDefaults[TrackArgs]
	svc *Service
}

// Work follows every tracked change once; one change failing does not stop the others.
func (w *TrackWorker) Work(ctx context.Context, _ *river.Job[TrackArgs]) error {
	return w.svc.Track(ctx)
}

// Track advances every tracked change: PR open -> merged or closed, merged -> ready or failed.
func (s *Service) Track(ctx context.Context) error {
	rows, err := s.q.ListTrackedAgentChanges(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range rows {
		if err := s.advance(ctx, r); err != nil {
			s.log.Warn("track agent change", "name", r.Name, "pr", r.PrNumber, "error", err)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) advance(ctx context.Context, r db.AgentChange) error {
	if r.State == "PR_OPEN" {
		if s.git == nil || r.PrNumber == 0 {
			return nil // still being opened, or GitOps is not configured here
		}
		pr, err := s.git.GetPR(ctx, r.PrNumber)
		switch {
		case errors.Is(err, github.ErrNotFound):
			_, err = s.setState(ctx, r, "CLOSED", "The pull request no longer exists.", nil, pgtype.Timestamptz{})
			return err
		case err != nil:
			return err
		case pr.Merged:
			merged := pgtype.Timestamptz{Time: pr.MergedAt, Valid: !pr.MergedAt.IsZero()}
			if !merged.Valid {
				merged = pgtype.Timestamptz{Time: s.now(), Valid: true}
			}
			r2, err := s.setState(ctx, r, "MERGED", "Merged. Waiting for Flux to apply it.", nil, merged)
			if err != nil {
				return err
			}
			_ = s.git.DeleteBranch(ctx, r.Branch) // GitHub may delete it on merge already
			r = r2
		case pr.State == "closed":
			_, err = s.setState(ctx, r, "CLOSED", "The pull request was closed without merging.", nil, pgtype.Timestamptz{})
			_ = s.git.DeleteBranch(ctx, r.Branch)
			return err
		default:
			return nil
		}
	}
	return s.rollout(ctx, r)
}

// rollout decides whether a merged change is live: Ready=True with observedGeneration current (the catalog applies
// that rule), and for edits a new generation or a grace period; a delete is done when the Agent is gone.
func (s *Service) rollout(ctx context.Context, r db.AgentChange) error {
	c := s.cat()
	if c == nil {
		return nil
	}
	entry, err := c.Lookup(ctx, r.Name)
	found := err == nil
	if err != nil && !errors.Is(err, catalog.ErrNotFound) {
		return err
	}
	age := s.now().Sub(r.MergedAt.Time)
	if !r.MergedAt.Valid {
		age = 0
	}
	state, msg := "MERGED", "Merged. Waiting for Flux to apply it."
	var conds []catalog.Condition
	if found {
		conds = entry.Conditions
	}
	switch r.Operation {
	case "DELETE":
		if !found {
			state, msg = "READY", "Removed."
		} else {
			msg = "Merged. Waiting for Flux to remove it."
		}
	case "CREATE":
		if found && entry.Ready {
			state, msg = "READY", ""
		} else if found {
			msg = notReady(entry)
		}
	default: // EDIT
		switch {
		case found && entry.Ready && (entry.Generation != r.BaseGeneration || age > editGrace):
			state, msg = "READY", ""
		case found && !entry.Ready:
			msg = notReady(entry)
		}
	}
	if state != "READY" && age > failAfter {
		state = "FAILED"
		if msg == "" || msg == "Merged. Waiting for Flux to apply it." {
			msg = "Merged, but the agent is still not Ready after 30 minutes. Check Flux and the Agent's conditions."
		}
	}
	if state == r.State && msg == r.Message && sameConditions(r.Conditions, conds) {
		return nil
	}
	_, err = s.setState(ctx, r, state, msg, conds, pgtype.Timestamptz{})
	return err
}

// notReady explains why a live Agent is not Ready: the first failing condition, ResolvedRefs first because it names
// the missing reference.
func notReady(e catalog.Entry) string {
	for _, want := range []string{"ResolvedRefs", "Accepted", "Compatible", "Ready"} {
		for _, c := range e.Conditions {
			if c.Type == want && c.Status != "True" && c.Message != "" {
				return fmt.Sprintf("%s: %s", c.Type, c.Message)
			}
		}
	}
	return "Merged. Waiting for the agent to become Ready."
}

func sameConditions(raw []byte, conds []catalog.Condition) bool {
	var old []catalog.Condition
	_ = json.Unmarshal(raw, &old)
	if len(old) != len(conds) {
		return false
	}
	for i := range old {
		if old[i] != conds[i] {
			return false
		}
	}
	return true
}

func (s *Service) setState(ctx context.Context, r db.AgentChange, state, msg string, conds []catalog.Condition, merged pgtype.Timestamptz) (db.AgentChange, error) {
	raw, err := json.Marshal(append([]catalog.Condition{}, conds...))
	if err != nil {
		return r, err
	}
	return s.q.SetAgentChangeState(ctx, db.SetAgentChangeStateParams{ID: r.ID, State: state, Message: msg, Conditions: raw, MergedAt: merged})
}

func trackPeriodic() *river.PeriodicJob {
	return river.NewPeriodicJob(river.PeriodicInterval(TrackInterval),
		func() (river.JobArgs, *river.InsertOpts) { return TrackArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

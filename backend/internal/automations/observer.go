package automations

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	a2ahttp "github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/approvals"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// Reasons shown to the owner and sent to the agent.
const (
	readOnlyReason  = "This automation is read-only: the action was rejected automatically."
	autoApproveNote = "Approved automatically by the automation policy"
	agentFailReason = "The agent run failed."
)

// runStateFor maps a task state to the run state it implies, or "" for states a run does not follow.
func runStateFor(s a2a.TaskState) string {
	switch s {
	case a2a.TaskStateSubmitted, a2a.TaskStateWorking:
		return runRunning
	case a2a.TaskStateInputRequired, a2a.TaskStateAuthRequired:
		return runWaiting
	case a2a.TaskStateCompleted:
		return runSucceeded
	case a2a.TaskStateFailed, a2a.TaskStateRejected:
		return runFailed
	case a2a.TaskStateCanceled:
		return runCanceled
	}
	return ""
}

// TaskUpdated implements a2a.Observer: it follows the chat's task into the run's state, tells the owner when a run
// finishes, and hands the approvals of read-only and auto-approve runs to the policy job. Chats that are not automation runs are
// one indexed lookup and nothing more.
func (s *Service) TaskUpdated(ctx context.Context, info a2ahttp.TaskInfo) {
	ctx = context.WithoutCancel(ctx)
	run, err := s.q.GetRunByThread(ctx, pg(info.Thread))
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		s.cfg.Logger.Error("look up run of chat", "chat", info.Thread, "error", err)
		return
	}
	state := runStateFor(info.State)
	if state == "" {
		return
	}
	reason := ""
	if state == runFailed {
		reason = agentFailReason
	}
	_, err = s.q.SetRunStateByThread(ctx, db.SetRunStateByThreadParams{ThreadID: pg(info.Thread), State: state, Error: reason})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.cfg.Logger.Error("update run state", "run", fromPG(run.ID), "error", err)
		return
	}
	changed := err == nil
	a, aerr := s.q.GetAutomation(ctx, run.AutomationID)
	if aerr != nil {
		return
	}
	if !finalState(run.State) && info.State == a2a.TaskStateInputRequired && info.Pause != nil && (a.Policy == policyReadOnly || a.Policy == policyAutoApprove) {
		if _, err := s.cfg.Jobs.Insert(ctx, PolicyArgs{Thread: info.Thread.String(), Owner: info.Owner.String()}, nil); err != nil {
			s.cfg.Logger.Error("queue policy enforcement", "run", fromPG(run.ID), "error", err)
		}
	}
	if !changed || s.cfg.Notifier == nil {
		return
	}
	switch {
	case state == runSucceeded && !loadSettings(a.NotificationSettings).OnlyApprovalOrFailure:
		if err := s.cfg.Notifier.RunFinished(ctx, info.Owner, info.Thread, "Automation finished: "+a.Name, run.TriggerDescription); err != nil {
			s.cfg.Logger.Warn("notify run finished", "run", fromPG(run.ID), "error", err)
		}
	case state == runFailed && info.State == a2a.TaskStateRejected:
		// The tracker already notifies a FAILED task; a REJECTED one is not covered by it.
		if err := s.cfg.Notifier.RunFailed(ctx, info.Owner, info.Thread, "Automation failed: "+a.Name, "The agent refused the task."); err != nil {
			s.cfg.Logger.Warn("notify run failure", "run", fromPG(run.ID), "error", err)
		}
	}
}

// AutoDecidedThread reports whether the chat belongs to a still-going run of an automation whose policy decides
// approvals itself (read-only, auto-approve). The approvals notifier asks it so that an approval that is settled
// at once does not wake its owner. Once the run has ended the policy no longer decides (enforcePolicy only acts
// on a waiting run), so an approval raised in a chat the owner continues by hand is theirs again — and wakes them.
func (s *Service) AutoDecidedThread(ctx context.Context, thread uuid.UUID) bool {
	run, err := s.q.GetRunByThread(ctx, pg(thread))
	if err != nil {
		return false
	}
	a, err := s.q.GetAutomation(ctx, run.AutomationID)
	return err == nil && !finalState(run.State) && (a.Policy == policyReadOnly || a.Policy == policyAutoApprove)
}

// ---- read-only and auto-approve policies ------------------------------------------------------------------------------------

// PolicyArgs is the job that settles the approvals of a read-only or auto-approve run. The kind keeps its
// original name so that jobs queued before auto-approve existed still find their worker.
type PolicyArgs struct {
	Thread string `json:"thread"`
	Owner  string `json:"owner"`
}

func (PolicyArgs) Kind() string { return "automations.read_only" }

// PolicyWorker enforces the automation's policy on the approvals its run raises. READ_ONLY rejects every tool
// approval on the spot; AUTO_APPROVE approves it, recorded as the policy's decision. An ask_user question has
// neither a refusal nor a meaningful automatic answer, so under both policies it cancels the task: the run ends
// as canceled and visibly, instead of guessing an answer or hanging until the approval expires. It is a job, not
// inline in the observer, because the tracker is still consuming the paused turn when the observer runs, and
// the decision resumes that very chat. APPROVAL_REQUIRED needs nothing here: the approvals module already asks
// the owner (Inbox and notification).
type PolicyWorker struct {
	river.WorkerDefaults[PolicyArgs]
	svc *Service
}

// pendingGrace is how long the job waits for the approval to appear before it gives up.
const pendingGrace = 5 * time.Minute

func (w *PolicyWorker) Work(ctx context.Context, job *river.Job[PolicyArgs]) error {
	thread, err1 := uuid.Parse(job.Args.Thread)
	owner, err2 := uuid.Parse(job.Args.Owner)
	if err := errors.Join(err1, err2); err != nil {
		return nil
	}
	again, err := w.svc.enforcePolicy(ctx, owner, thread, job.CreatedAt)
	if err != nil {
		return err
	}
	if again {
		return river.JobSnooze(2 * time.Second)
	}
	return nil
}

// enforcePolicy settles the run's pending approvals as its automation's policy says; again reports that the job
// should look once more (the approval is not created yet, or the chat is still busy).
func (s *Service) enforcePolicy(ctx context.Context, owner, thread uuid.UUID, queued time.Time) (again bool, err error) {
	run, err := s.q.GetRunByThread(ctx, pg(thread))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && run.State != runWaiting) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	a, err := s.q.GetAutomation(ctx, run.AutomationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if a.Policy != policyReadOnly && a.Policy != policyAutoApprove {
		return false, nil
	}
	var appr Approvals
	if s.cfg.Approvals != nil {
		appr = s.cfg.Approvals()
	}
	if appr == nil {
		return false, errors.New("approvals are not available")
	}
	who := approvals.Identity{UserID: owner, Via: "automation:" + fromPG(a.ID).String() + " " + strings.ToLower(strings.ReplaceAll(a.Policy, "_", "-")), Token: func() (string, error) { return s.cfg.Tokens.TokenForUser(ctx, owner) }}
	list, _, err := appr.List(ctx, who, approvals.ListOptions{Chat: &thread, Limit: 50})
	if err != nil {
		return false, err
	}
	pending := 0
	for _, ap := range list {
		if ap.GetState() != harnessv1.ApprovalState_APPROVAL_STATE_PENDING {
			continue
		}
		id, err := uuid.Parse(ap.GetId())
		if err != nil {
			continue
		}
		pending++
		switch {
		case ap.GetKind() != harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL:
			_, err = appr.Cancel(ctx, who, id)
		case a.Policy == policyAutoApprove:
			_, err = appr.ApproveWithReason(ctx, who, id, autoApproveNote)
		default:
			_, err = appr.Reject(ctx, who, id, readOnlyReason)
		}
		var state *approvals.StateError
		switch {
		case err == nil, errors.As(err, &state):
		case errors.Is(err, approvals.ErrBusy):
			again = true
		default:
			return false, err
		}
	}
	if pending == 0 {
		return s.cfg.Now().Sub(queued) < pendingGrace, nil
	}
	return again, nil
}

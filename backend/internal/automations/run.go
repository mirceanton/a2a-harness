package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"
	"google.golang.org/protobuf/encoding/protojson"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// summaryLimit caps the previous run's outcome carried into the next prompt.
const summaryLimit = 1500

// RunWorker executes queued runs.
type RunWorker struct {
	river.WorkerDefaults[RunArgs]
	svc *Service
}

// Work runs one run. Problems the owner must fix (a lost session, a deleted agent, a broken template) fail the run
// and notify; transient ones (database, catalog outage) are retried by River, and fail the run on the last attempt.
func (w *RunWorker) Work(ctx context.Context, job *river.Job[RunArgs]) error {
	id, err := uuid.Parse(job.Args.RunID)
	if err != nil {
		return nil
	}
	err = w.svc.execute(ctx, id, job.Args.Payload)
	if err != nil && job.Attempt >= job.MaxAttempts {
		w.svc.cfg.Logger.Error("automation run gave up", "run", id, "error", err)
		w.svc.fail(ctx, id, "The run could not be started; it was retried and gave up.")
		return nil
	}
	return err
}

// fatal marks an error as final for the run: the owner is told and River does not retry.
type fatal struct{ reason string }

func (e *fatal) Error() string { return e.reason }

func (s *Service) execute(ctx context.Context, runID uuid.UUID, payload []byte) error {
	run, err := s.q.GetRun(ctx, pg(runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // the automation was deleted
	}
	if err != nil {
		return err
	}
	if run.State != runQueued {
		return nil // canceled, or a repeat of a job that already started
	}
	a, err := s.q.GetAutomation(ctx, run.AutomationID)
	if err != nil {
		return err
	}
	err = s.start(ctx, run, a, payload)
	var f *fatal
	if errors.As(err, &f) {
		s.fail(ctx, runID, f.reason)
		return nil
	}
	return err
}

func (s *Service) start(ctx context.Context, run db.Run, a db.Automation, payload []byte) error {
	owner := fromPG(run.OwnerID)
	target := targetOf(a.Target)
	if target == nil {
		return &fatal{"The automation's target is unreadable."}
	}
	entry, err := s.lookup(ctx, target.GetName())
	switch {
	case errors.Is(err, ErrInvalid):
		return &fatal{fmt.Sprintf("The target %q is not available for automations any more.", target.GetName())}
	case err != nil:
		return err
	case !entry.Ready:
		return &fatal{fmt.Sprintf("The target %q is not ready.", entry.Name)}
	}
	if s.cfg.Tokens == nil {
		return errors.New("no token source")
	}
	token, err := s.cfg.Tokens.TokenForUser(ctx, owner)
	if err != nil || token == "" {
		return &fatal{"Your sign-in session expired, so the run could not act as you. Sign in to the app again."}
	}
	if err := s.preflight(ctx, owner, entry); err != nil {
		return err
	}
	prompt, err := render(a.PromptTemplate, payload)
	if err != nil {
		return &fatal{err.Error()}
	}
	if a.Continuity {
		if summary, err := s.continuity(ctx, run); err != nil {
			s.cfg.Logger.Warn("continuity summary", "run", fromPG(run.ID), "error", err)
		} else if summary != "" {
			prompt = summary + "\n\n---\n\n" + prompt
		}
	}
	thread, err := s.createChat(ctx, run, a, entry.Name, target, prompt)
	if err != nil || thread == uuid.Nil {
		return err // thread is Nil when the run was canceled meanwhile
	}
	runner := s.runner()
	if runner == nil {
		s.finish(ctx, fromPG(run.ID), runFailed, "Agents are not available.")
		return nil
	}
	// A fresh chat has no A2A context, so the agent opens a new one: one run, one contextId.
	if _, err := runner.Send(ctx, a2a.Turn{Owner: owner, Thread: thread, Agent: entry.Ref, AgentName: entry.Name, Text: prompt, Token: token, MessageID: fromPG(run.ID).String()}); err != nil {
		s.cfg.Logger.Warn("send automation prompt", "run", fromPG(run.ID), "error", err)
		reason := "The agent could not be started."
		if errors.Is(err, a2a.ErrNoToken) {
			reason = "Your sign-in session expired, so the run could not act as you. Sign in to the app again."
		}
		s.finish(ctx, fromPG(run.ID), runFailed, reason)
	}
	return nil
}

// preflight fails the run when the agent acts through an app the owner has not connected (or whose credential
// expired). A disabled credential store or a failed lookup lets the run start: the gateway still refuses it.
func (s *Service) preflight(ctx context.Context, owner uuid.UUID, entry catalog.Entry) error {
	if s.cfg.Connections == nil {
		return nil
	}
	checker := s.cfg.Connections()
	if checker == nil {
		return nil
	}
	gaps, err := checker.Check(ctx, owner, entry.UserMCPServers)
	if err != nil {
		checker.Log("automation agent "+entry.Name, err)
		return nil
	}
	if len(gaps) == 0 {
		return nil
	}
	return &fatal{gaps[0].Reason("the "+entry.Name+" agent") + " Open Profile → Connected apps, then run the automation again."}
}

func (s *Service) runner() Runner {
	if s.cfg.Runner == nil {
		return nil
	}
	return s.cfg.Runner()
}

// createChat stores the run's chat, its first message and the link from the run in one transaction. It returns
// a Nil id when the run left QUEUED meanwhile (the owner canceled it).
func (s *Service) createChat(ctx context.Context, run db.Run, a db.Automation, agentName string, target *harnessv1.AgentTarget, prompt string) (uuid.UUID, error) {
	chatTarget, err := protojson.Marshal(&harnessv1.Target{Target: &harnessv1.Target_Agent{Agent: &harnessv1.AgentTarget{Name: agentName, Kind: target.GetKind()}}})
	if err != nil {
		return uuid.Nil, err
	}
	part, err := protojson.Marshal(&harnessv1.Part{Content: &harnessv1.Part_Text{Text: prompt}})
	if err != nil {
		return uuid.Nil, err
	}
	parts, err := json.Marshal([]json.RawMessage{part})
	if err != nil {
		return uuid.Nil, err
	}
	tx, err := s.cfg.Pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)
	th, err := q.CreateThread(ctx, db.CreateThreadParams{OwnerID: run.OwnerID, TargetKind: "AGENT", AgentName: pgtype.Text{String: agentName, Valid: true},
		Target: chatTarget, McpServerIds: []byte("[]"), Title: a.Name, Origin: "AUTOMATION_RUN"})
	if err != nil {
		return uuid.Nil, err
	}
	if _, err = q.AttachRunThread(ctx, db.AttachRunThreadParams{ID: run.ID, ThreadID: th.ID}); errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	} else if err != nil {
		return uuid.Nil, err
	}
	if err = q.LockThreadTarget(ctx, db.LockThreadTargetParams{ID: th.ID, Title: a.Name}); err != nil {
		return uuid.Nil, err
	}
	if _, err = q.CreateUserMessage(ctx, db.CreateUserMessageParams{ThreadID: th.ID, ContentParts: parts,
		RequestID: pgtype.Text{String: fromPG(run.ID).String(), Valid: true}}); err != nil {
		return uuid.Nil, err
	}
	return fromPG(th.ID), tx.Commit(ctx)
}

// continuity summarises the previous finished run: its state and the end of its last agent message, cut to
// summaryLimit characters. The new run still gets a fresh context; only this text carries over.
func (s *Service) continuity(ctx context.Context, run db.Run) (string, error) {
	prev, err := s.q.PreviousRunThread(ctx, db.PreviousRunThreadParams{AutomationID: run.AutomationID, ID: run.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	pr, err := s.q.GetRunByThread(ctx, prev)
	if err != nil {
		return "", err
	}
	msg, err := s.q.LastAgentMessage(ctx, prev)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Sprintf("Summary of the previous run (%s): it produced no answer.", strings.ToLower(pr.State)), nil
	}
	if err != nil {
		return "", err
	}
	text := messageText(msg.ContentParts)
	if utf8.RuneCountInString(text) > summaryLimit {
		text = "…" + string([]rune(text)[utf8.RuneCountInString(text)-summaryLimit:])
	}
	if text == "" {
		return fmt.Sprintf("Summary of the previous run (%s): it produced no answer.", strings.ToLower(pr.State)), nil
	}
	return fmt.Sprintf("Summary of the previous run (%s), started %s:\n%s", strings.ToLower(pr.State), pr.StartedAt.Time.UTC().Format("2006-01-02 15:04 UTC"), text), nil
}

// messageText joins the text parts of a stored message (a JSON array of protojson Parts).
func messageText(raw []byte) string {
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var texts []string
	for _, p := range parts {
		var part harnessv1.Part
		if protojson.Unmarshal(p, &part) == nil && part.GetText() != "" {
			texts = append(texts, part.GetText())
		}
	}
	return strings.TrimSpace(strings.Join(texts, "\n"))
}

// fail ends a run that never got going: the run is marked failed, and the owner is told.
func (s *Service) fail(ctx context.Context, runID uuid.UUID, reason string) {
	s.finish(ctx, runID, runFailed, reason)
}

// finish moves a non-final run to a final state and notifies the owner of a failure.
func (s *Service) finish(ctx context.Context, runID uuid.UUID, state, reason string) {
	ctx = context.WithoutCancel(ctx)
	run, err := s.q.FinishRun(ctx, db.FinishRunParams{ID: pg(runID), State: state, Error: reason})
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		s.cfg.Logger.Error("finish run", "run", runID, "error", err)
		return
	}
	if state != runFailed || s.cfg.Notifier == nil {
		return
	}
	name := "Automation"
	if a, err := s.q.GetAutomation(ctx, run.AutomationID); err == nil {
		name = a.Name
	}
	if err := s.cfg.Notifier.RunFailed(ctx, fromPG(run.OwnerID), fromPG(run.ThreadID), "Automation failed: "+name, reason); err != nil {
		s.cfg.Logger.Warn("notify run failure", "run", runID, "error", err)
	}
}

package approvals

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	a2ahttp "github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// toolPause serves the captured S3 tool_approval_request and, once answered, the captured resume.
func toolPause(e *env) {
	e.k.stream = func(_ context.Context, c call, emit func(a2a.Event)) string {
		if c.message(e.t).TaskID == "" {
			emitAll(capture(e.t, "s3-pause.sse", "task-a", "ctx-a"), emit)
			return ""
		}
		emitAll(capture(e.t, "s3-resume.sse", "task-a", "ctx-a"), emit)
		return ""
	}
}

func stateErr(t *testing.T, err error, want harnessv1.ApprovalState) {
	t.Helper()
	var s *StateError
	if !errors.As(err, &s) || s.State != want {
		t.Fatalf("error = %v, want state %s", err, want)
	}
}

func chatEventKinds(t *testing.T, e *env, thread uuid.UUID) (decided []harnessv1.ApprovalState, errs int) {
	t.Helper()
	events, err := a2ahttp.NewStore(e.pool, e.q).Events(context.Background(), thread)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if d := ev.GetApprovalDecided(); d != nil {
			decided = append(decided, d.GetState())
		}
		if ev.GetError() != nil {
			errs++
		}
	}
	return decided, errs
}

func TestPauseBecomesAnApprovalAndApprovingResumesTheTask(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")

	if ap.State != "PENDING" || ap.Kind != "TOOL_APPROVAL" || ap.Title != "utils_calculate" || ap.RequestingAgent != "gitops-fixer" || ap.MemberAgent != "" {
		t.Fatalf("approval = %+v", ap)
	}
	if ttl := ap.ExpiresAt.Time.Sub(ap.CreatedAt.Time); ttl < 23*time.Hour || ttl > 25*time.Hour {
		t.Fatalf("default expiry = %v after creation", ttl)
	}
	tools, _ := toolsOf(ap.Tools)
	if len(tools) != 1 || tools[0].GetName() != "utils_calculate" || tools[0].GetArgs().AsMap()["expression"] != "12*12" || tools[0].GetId() == "" {
		t.Fatalf("tools = %v", tools)
	}
	if n := e.notifier.all(); len(n) != 1 || n[0].owner != owner || n[0].approval != fromPG(ap.ID) || n[0].thread != thread || n[0].title != "utils_calculate" {
		t.Fatalf("notifications = %+v", n)
	}
	if got := e.audit(ap.ID); len(got) != 1 || got[0] != "approval.create" {
		t.Fatalf("audit = %v", got)
	}

	// Seeing the same pause again (reconnect, reconcile) must not create a second approval.
	e.svc.TaskUpdated(context.Background(), a2ahttp.TaskInfo{Owner: owner, Thread: thread, TaskID: "task-a", ContextID: "ctx-a", State: a2a.TaskStateInputRequired,
		Pause: &a2ahttp.Pause{Kind: harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL, Tools: []*harnessv1.ApprovalTool{{Id: tools[0].GetId(), Name: "utils_calculate"}}}})
	e.pending(thread)
	if len(e.notifier.all()) != 1 {
		t.Fatal("a repeated pause must not notify again")
	}

	got, err := e.svc.Approve(context.Background(), who(owner), fromPG(ap.ID))
	if err != nil || got.GetState() != harnessv1.ApprovalState_APPROVAL_STATE_APPROVED || got.GetDecidedAt() == nil {
		t.Fatalf("approve: %v %v", got, err)
	}
	resumes := e.k.resumes(t)
	if len(resumes) != 1 {
		t.Fatalf("resume calls = %d", len(resumes))
	}
	m, payload := resumes[0].message(t), resumes[0].hitl(t)
	list, _ := payload["approvals"].([]any)
	first, _ := list[0].(map[string]any)
	if m.TaskID != "task-a" || m.ContextID != "ctx-a" || payload["type"] != "tool_approval_response" || first["id"] != tools[0].GetId() || first["approved"] != true {
		t.Fatalf("resume = %+v %v", m, payload)
	}
	// The chat continues live through the tracker: the same task completes.
	eventually(t, "the task to complete", func() bool { return e.taskState(thread, "task-a", owner) == "COMPLETED" })
	if got := e.audit(ap.ID); len(got) != 2 || got[1] != "approval.approve" {
		t.Fatalf("audit = %v", got)
	}
	decided, errs := chatEventKinds(t, e, thread)
	if len(decided) != 1 || decided[0] != harnessv1.ApprovalState_APPROVAL_STATE_APPROVED || errs != 0 {
		t.Fatalf("approval_decided events %v, errors %d", decided, errs)
	}

	// Deciding twice is refused with the stored state, and nothing more reaches Kagent.
	_, err = e.svc.Approve(context.Background(), who(owner), fromPG(ap.ID))
	stateErr(t, err, harnessv1.ApprovalState_APPROVAL_STATE_APPROVED)
	if len(e.k.resumes(t)) != 1 {
		t.Fatal("a decided approval must not be sent again")
	}
}

func TestRejectingSendsTheReasonToTheAgent(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")

	got, err := e.svc.Reject(context.Background(), who(owner), fromPG(ap.ID), "Not on a Friday")
	if err != nil || got.GetState() != harnessv1.ApprovalState_APPROVAL_STATE_REJECTED {
		t.Fatalf("reject: %v %v", got, err)
	}
	payload := e.k.resumes(t)[0].hitl(t)
	entry := payload["approvals"].([]any)[0].(map[string]any)
	if entry["approved"] != false || entry["rejection_reason"] != "Not on a Friday" {
		t.Fatalf("response = %v", payload)
	}
	if a := e.audit(ap.ID); a[len(a)-1] != "approval.reject" {
		t.Fatalf("audit = %v", a)
	}
}

func TestOnlyTheOwnerDecides(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	owner, other, boss := e.user("alice"), e.user("mallory"), e.user("root")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	id := fromPG(ap.ID)
	ctx := context.Background()

	if _, err := e.svc.Approve(ctx, who(other), id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user approving: %v", err)
	}
	if _, err := e.svc.Reject(ctx, who(other), id, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user rejecting: %v", err)
	}
	if _, err := e.svc.Get(ctx, admin(boss), id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an admin reading someone's approval: %v", err)
	}
	// Admins can cancel but never approve or reject.
	if _, err := e.svc.Approve(ctx, admin(boss), id); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin approving: %v", err)
	}
	if _, err := e.svc.Reject(ctx, admin(boss), id, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("admin rejecting: %v", err)
	}
	if _, err := e.svc.Cancel(ctx, who(other), id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user cancelling: %v", err)
	}
	if e.state(ap.ID) != "PENDING" || len(e.k.resumes(t)) != 0 || len(e.k.callsOf("CancelTask")) != 0 {
		t.Fatal("refused decisions must change nothing and never reach Kagent")
	}
}

func TestAdminCanCancel(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	e.k.unary = func(c call) any {
		return &a2a.Task{ID: "task-a", ContextID: "ctx-a", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}
	}
	owner, boss := e.user("alice"), e.user("root")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")

	got, err := e.svc.Cancel(context.Background(), admin(boss), fromPG(ap.ID))
	if err != nil || got.GetState() != harnessv1.ApprovalState_APPROVAL_STATE_CANCELED {
		t.Fatalf("cancel: %v %v", got, err)
	}
	if len(e.k.callsOf("CancelTask")) != 1 || len(e.k.resumes(t)) != 0 {
		t.Fatal("cancelling cancels the task and does not approve")
	}
	eventually(t, "the task to be cancelled", func() bool { return e.taskState(thread, "task-a", owner) == "CANCELED" })
	entries, err := e.q.ListAuditLogForSubject(context.Background(), db.ListAuditLogForSubjectParams{SubjectType: "approval", SubjectID: fromPG(ap.ID).String(), Limit: 10})
	if err != nil || entries[0].Action != "approval.cancel" || fromPG(entries[0].ActorID) != boss {
		t.Fatalf("audit = %+v %v", entries, err)
	}
	_, err = e.svc.Approve(context.Background(), who(owner), fromPG(ap.ID))
	stateErr(t, err, harnessv1.ApprovalState_APPROVAL_STATE_CANCELED)
}

func TestTheOwnerCanCancelToo(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	e.k.unary = func(call) any {
		return &a2a.Task{ID: "task-a", ContextID: "ctx-a", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}
	}
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	if got, err := e.svc.Cancel(context.Background(), who(owner), fromPG(ap.ID)); err != nil || got.GetState() != harnessv1.ApprovalState_APPROVAL_STATE_CANCELED {
		t.Fatalf("owner cancel: %v %v", got, err)
	}
}

func TestExpiryRejectsThePauseAfterTheTTL(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.TTL = time.Hour })
	toolPause(e)
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")

	if n, err := e.svc.ExpireDue(context.Background(), 10); err != nil || n != 0 {
		t.Fatalf("expired before the time: %d %v", n, err)
	}
	e.advance(time.Hour + time.Second)
	if n, err := e.svc.ExpireDue(context.Background(), 10); err != nil || n != 1 {
		t.Fatalf("expired = %d %v", n, err)
	}
	if e.state(ap.ID) != "EXPIRED" {
		t.Fatalf("state = %s", e.state(ap.ID))
	}
	entry := e.k.resumes(t)[0].hitl(t)["approvals"].([]any)[0].(map[string]any)
	if entry["approved"] != false || entry["rejection_reason"] != "Approval expired" {
		t.Fatalf("expiry response = %v", entry)
	}
	eventually(t, "the task to complete", func() bool { return e.taskState(thread, "task-a", owner) == "COMPLETED" })
	if a := e.audit(ap.ID); a[len(a)-1] != "approval.expire" {
		t.Fatalf("audit = %v", a)
	}
	if n, _ := e.svc.ExpireDue(context.Background(), 10); n != 0 || len(e.k.resumes(t)) != 1 {
		t.Fatal("an expired approval is not expired again")
	}
}

func TestDecidingAfterTheTimeExpiresInstead(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.TTL = time.Hour })
	toolPause(e)
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	e.advance(2 * time.Hour)

	_, err := e.svc.Approve(context.Background(), who(owner), fromPG(ap.ID))
	stateErr(t, err, harnessv1.ApprovalState_APPROVAL_STATE_EXPIRED)
	entry := e.k.resumes(t)[0].hitl(t)["approvals"].([]any)[0].(map[string]any)
	if entry["approved"] != false || len(e.k.resumes(t)) != 1 {
		t.Fatalf("a late approval must reject, once: %v", entry)
	}
}

// The decision and the expiry job race for one transition; whoever loses must send nothing.
func TestExpiryRacingADecision(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.TTL = time.Hour })
	toolPause(e)
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	id := fromPG(ap.ID)

	// The owner's approval is in flight (the approval already holds the row) while the job runs.
	inflight, release := make(chan struct{}), make(chan struct{})
	base := e.k.stream
	e.k.stream = func(ctx context.Context, c call, emit func(a2a.Event)) string {
		if c.message(t).TaskID != "" {
			close(inflight)
			<-release
		}
		return base(ctx, c, emit)
	}
	var wg sync.WaitGroup
	var approveErr error
	wg.Go(func() { _, approveErr = e.svc.Approve(context.Background(), who(owner), id) })
	<-inflight
	e.advance(25 * time.Hour)
	if n, err := e.svc.ExpireDue(context.Background(), 10); err != nil || n != 0 {
		t.Fatalf("the job expired an approval that is being decided: %d %v", n, err)
	}
	close(release)
	wg.Wait()
	if approveErr != nil || e.state(ap.ID) != "APPROVED" || len(e.k.resumes(t)) != 1 {
		t.Fatalf("approve = %v, state %s, resumes %d", approveErr, e.state(ap.ID), len(e.k.resumes(t)))
	}

	// The other way round: the job holds the row first, so the owner is told it expired.
	e2 := newEnv(t, func(c *Config) { c.TTL = time.Hour })
	toolPause(e2)
	owner2 := e2.user("alice")
	thread2 := e2.thread(owner2, "gitops-fixer")
	ap2 := e2.pause(owner2, thread2, "gitops-fixer")
	if _, err := e2.q.TransitionApproval(context.Background(), db.TransitionApprovalParams{ID: ap2.ID, FromState: "PENDING", ToState: "EXPIRED", Reason: "x"}); err != nil {
		t.Fatal(err)
	}
	_, err := e2.svc.Approve(context.Background(), who(owner2), fromPG(ap2.ID))
	stateErr(t, err, harnessv1.ApprovalState_APPROVAL_STATE_EXPIRED)
	if len(e2.k.resumes(t)) != 0 {
		t.Fatal("the loser of the race must not message the agent")
	}
}

func TestManyDecidersSendExactlyOneMessage(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.TTL = time.Hour })
	toolPause(e)
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	e.advance(2 * time.Hour)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { _, _ = e.svc.ExpireDue(context.Background(), 10) })
		wg.Go(func() { _, _ = e.svc.Approve(context.Background(), who(owner), fromPG(ap.ID)) })
	}
	wg.Wait()
	if n := len(e.k.resumes(t)); n != 1 {
		t.Fatalf("messages to the agent = %d, want 1", n)
	}
}

func TestADecisionOnAFinishedTaskIsReportedAsAlreadyDecided(t *testing.T) {
	e := newEnv(t, nil)
	e.k.stream = func(_ context.Context, c call, emit func(a2a.Event)) string {
		if c.message(t).TaskID == "" {
			emitAll(capture(t, "s3-pause.sse", "task-a", "ctx-a"), emit)
			return ""
		}
		return terminalError // Kagent: -32004 UNSUPPORTED_OPERATION
	}
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")

	_, err := e.svc.Approve(context.Background(), who(owner), fromPG(ap.ID))
	stateErr(t, err, harnessv1.ApprovalState_APPROVAL_STATE_EXPIRED)
	if e.state(ap.ID) != "EXPIRED" {
		t.Fatalf("state = %s", e.state(ap.ID))
	}
	if _, errs := chatEventKinds(t, e, thread); errs != 0 {
		t.Fatal("a late decision must not put an error into the chat")
	}
	if a := e.audit(ap.ID); a[len(a)-1] != "approval.expire" {
		t.Fatalf("audit = %v", a)
	}
}

func TestAnExpiryThatFindsTheTaskFinishedSucceeds(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.TTL = time.Hour })
	e.k.stream = func(_ context.Context, c call, emit func(a2a.Event)) string {
		if c.message(t).TaskID == "" {
			emitAll(capture(t, "s3-pause.sse", "task-a", "ctx-a"), emit)
			return ""
		}
		return terminalError
	}
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	e.advance(2 * time.Hour)
	if n, err := e.svc.ExpireDue(context.Background(), 10); err != nil || n != 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	if e.state(ap.ID) != "EXPIRED" {
		t.Fatalf("state = %s", e.state(ap.ID))
	}
}

func TestAFailedSendLeavesTheApprovalPending(t *testing.T) {
	e := newEnv(t, nil)
	fail := true
	e.k.stream = func(_ context.Context, c call, emit func(a2a.Event)) string {
		switch {
		case c.message(t).TaskID == "":
			emitAll(capture(t, "s3-pause.sse", "task-a", "ctx-a"), emit)
		case fail:
			return `{"code":-32603,"message":"agent restarting"}`
		default:
			emitAll(capture(t, "s3-resume.sse", "task-a", "ctx-a"), emit)
		}
		return ""
	}
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")

	if _, err := e.svc.Approve(context.Background(), who(owner), fromPG(ap.ID)); err == nil {
		t.Fatal("approve should report the failure")
	}
	if e.state(ap.ID) != "PENDING" {
		t.Fatalf("state after a failed send = %s", e.state(ap.ID))
	}
	fail = false
	if _, err := e.svc.Approve(context.Background(), who(owner), fromPG(ap.ID)); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestTeamPauseOnTheLeadsTaskNamesTheMember(t *testing.T) {
	e := newEnv(t, nil)
	e.k.stream = func(_ context.Context, c call, emit func(a2a.Event)) string {
		if c.message(t).TaskID == "" {
			emitAll(capture(t, "s2-team-pause.json", "task-lead", "ctx-lead"), emit) // flat payload, no nested block (S2)
			return ""
		}
		emitAll(capture(t, "s2-team-approved.json", "task-lead", "ctx-lead"), emit)
		return ""
	}
	owner := e.user("alice")
	thread := e.thread(owner, "coordinator")
	ap := e.pause(owner, thread, "coordinator")

	if ap.RequestingAgent != "coordinator" || ap.MemberAgent != "calculator" || ap.Kind != "TOOL_APPROVAL" {
		t.Fatalf("approval = %+v", ap)
	}
	list, total, err := e.svc.List(context.Background(), who(owner), ListOptions{Limit: 10})
	if err != nil || total != 1 || len(list) != 1 || list[0].GetAgentName() != "calculator" || list[0].GetChatId() != thread.String() {
		t.Fatalf("list = %v %d %v", list, total, err)
	}
	if _, err := e.svc.Approve(context.Background(), who(owner), fromPG(ap.ID)); err != nil {
		t.Fatal(err)
	}
	// The answer goes to the lead's task and context; Kagent routes it to the member.
	m := e.k.resumes(t)[0].message(t)
	if m.TaskID != "task-lead" || m.ContextID != "ctx-lead" {
		t.Fatalf("resume went to %s/%s", m.TaskID, m.ContextID)
	}
	eventually(t, "the lead task to complete", func() bool { return e.taskState(thread, "task-lead", owner) == "COMPLETED" })
}

func TestAskUserIsAnsweredNotApproved(t *testing.T) {
	e := newEnv(t, nil)
	e.k.stream = func(_ context.Context, c call, emit func(a2a.Event)) string {
		if c.message(t).TaskID == "" {
			emitAll(capture(t, "s3-ask-user.json", "task-q", "ctx-q"), emit)
			return ""
		}
		emit(&a2a.Task{ID: "task-q", ContextID: "ctx-q", Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}})
		return ""
	}
	owner := e.user("alice")
	thread := e.thread(owner, "asker")
	ap := e.pause(owner, thread, "asker")
	id := fromPG(ap.ID)
	ctx := context.Background()
	if ap.Kind != "ASK_USER" || ap.Title != "What is your favourite number?" || ap.RequestID == "" {
		t.Fatalf("approval = %+v", ap)
	}
	if _, err := e.svc.Approve(ctx, who(owner), id); !errors.Is(err, ErrWrongKind) {
		t.Fatalf("approving a question: %v", err)
	}
	if _, err := e.svc.Answer(ctx, who(owner), id, nil); !errors.Is(err, ErrBadAnswers) {
		t.Fatalf("no answers: %v", err)
	}
	if _, err := e.svc.Answer(ctx, who(e.user("mallory")), id, [][]string{{"42"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("someone else answering: %v", err)
	}
	if _, err := e.svc.Answer(ctx, who(owner), id, [][]string{{"42"}}); err != nil {
		t.Fatal(err)
	}
	payload := e.k.resumes(t)[0].hitl(t)
	answers := payload["answers"].([]any)[0].(map[string]any)["answer"].([]any)
	if payload["type"] != "ask_user_response" || payload["id"] != ap.RequestID || answers[0] != "42" {
		t.Fatalf("answer = %v", payload)
	}
	eventually(t, "the task to complete", func() bool { return e.taskState(thread, "task-q", owner) == "COMPLETED" })
}

func TestAskUserExpiryCancelsTheTask(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.TTL = time.Minute })
	e.k.stream = func(_ context.Context, c call, emit func(a2a.Event)) string {
		emitAll(capture(t, "s3-ask-user.json", "task-q", "ctx-q"), emit)
		return ""
	}
	e.k.unary = func(call) any {
		return &a2a.Task{ID: "task-q", ContextID: "ctx-q", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}
	}
	owner := e.user("alice")
	thread := e.thread(owner, "asker")
	ap := e.pause(owner, thread, "asker")
	e.advance(time.Hour)
	if n, err := e.svc.ExpireDue(context.Background(), 10); err != nil || n != 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	if e.state(ap.ID) != "EXPIRED" || len(e.k.callsOf("CancelTask")) != 1 || len(e.k.resumes(t)) != 0 {
		t.Fatal("an unanswered question has no refusal; its task is cancelled")
	}
}

func TestATaskThatEndsSettlesItsPendingApproval(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")

	// Cancelled from the chat (not through the approval): the observer sees the task end.
	e.svc.TaskUpdated(context.Background(), a2ahttp.TaskInfo{Owner: owner, Thread: thread, TaskID: "task-a", ContextID: "ctx-a", State: a2a.TaskStateCanceled})
	if e.state(ap.ID) != "CANCELED" {
		t.Fatalf("state = %s", e.state(ap.ID))
	}
	if decided, _ := chatEventKinds(t, e, thread); len(decided) != 1 || decided[0] != harnessv1.ApprovalState_APPROVAL_STATE_CANCELED {
		t.Fatalf("chat events = %v", decided)
	}
	if len(e.k.resumes(t)) != 0 {
		t.Fatal("nothing to send to a finished task")
	}
}

func TestPausesWithoutAStructuredPayloadAreNotApprovals(t *testing.T) {
	e := newEnv(t, nil)
	owner := e.user("alice")
	thread := e.thread(owner, "gitops-fixer")
	e.svc.TaskUpdated(context.Background(), a2ahttp.TaskInfo{Owner: owner, Thread: thread, TaskID: "task-x", State: a2a.TaskStateInputRequired,
		Pause: &a2ahttp.Pause{Hint: "please type something"}})
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM approvals`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("approvals = %d %v", n, err)
	}
}

func TestListOrdersPendingFirstAndScopesToTheOwner(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	owner, other := e.user("alice"), e.user("bob")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	// A second chat with a pause that expires earlier.
	e.k.stream = func(_ context.Context, c call, emit func(a2a.Event)) string {
		emitAll(capture(t, "s3-ask-user.json", "task-q", "ctx-q"), emit)
		return ""
	}
	thread2 := e.thread(owner, "asker")
	soon := e.pause(owner, thread2, "asker")
	if _, err := e.pool.Exec(context.Background(), `UPDATE approvals SET expires_at=now()+interval '1 hour' WHERE id=$1`, soon.ID); err != nil {
		t.Fatal(err)
	}
	// An approval of someone else's chat never shows up.
	e.k.stream = func(_ context.Context, c call, emit func(a2a.Event)) string {
		emitAll(capture(t, "s3-pause.sse", "task-b", "ctx-b"), emit)
		return ""
	}
	e.pause(other, e.thread(other, "gitops-fixer"), "gitops-fixer")

	ctx := context.Background()
	list, total, err := e.svc.List(ctx, who(owner), ListOptions{Limit: 10})
	if err != nil || total != 2 || len(list) != 2 || list[0].GetId() != fromPG(soon.ID).String() || list[1].GetId() != fromPG(ap.ID).String() {
		t.Fatalf("pending list = %v %d %v", list, total, err)
	}
	only, _, err := e.svc.List(ctx, who(owner), ListOptions{Chat: &thread, Limit: 10})
	if err != nil || len(only) != 1 || only[0].GetChatId() != thread.String() {
		t.Fatalf("chat filter = %v %v", only, err)
	}
	if _, err = e.q.TransitionApproval(ctx, db.TransitionApprovalParams{ID: ap.ID, FromState: "PENDING", ToState: "REJECTED"}); err != nil {
		t.Fatal(err)
	}
	pending, total, _ := e.svc.List(ctx, who(owner), ListOptions{Limit: 10})
	all, _, _ := e.svc.List(ctx, who(owner), ListOptions{Limit: 10, IncludeDecided: true})
	if len(pending) != 1 || total != 1 || len(all) != 2 || all[0].GetState() != harnessv1.ApprovalState_APPROVAL_STATE_PENDING || all[1].GetState() != harnessv1.ApprovalState_APPROVAL_STATE_REJECTED {
		t.Fatalf("decided handling: pending %d total %d all %v", len(pending), total, all)
	}
}

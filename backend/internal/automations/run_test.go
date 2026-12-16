package automations

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/approvals"
	"github.com/mirceanton/a2a-harness/backend/internal/chats/generic"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// emptyAlert is an Alertmanager-shaped payload with nothing in it.
const emptyAlert = `{"commonLabels":{},"alerts":[]}`

// ---- definitions -----------------------------------------------------------------------------------------

func TestTargetsAreSpecializedAgentsAndTeamsOnly(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner")
	ctx := context.Background()
	for name, target := range map[string]string{"the generic agent": generic.DefaultAgent.Name, "an unknown agent": "nope", "no target": ""} {
		a := schedule24("x", "0 9 * * *", "UTC")
		a.Target = &harnessv1.AgentTarget{Name: target}
		if _, _, err := e.svc.Create(ctx, owner, a); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	a := schedule24("x", "0 9 * * *", "UTC")
	a.Target = &harnessv1.AgentTarget{Name: generic.DefaultAgent.Name}
	_, _, err := e.svc.Create(ctx, owner, a)
	if err == nil || !strings.Contains(err.Error(), "generic chat agent") {
		t.Errorf("the refusal does not say why: %v", err)
	}
	// The kind comes from the catalog, whatever the request says.
	a = webhookAuto("team")
	a.Target = &harnessv1.AgentTarget{Name: "sre-team", Kind: harnessv1.AgentKind_AGENT_KIND_AGENT}
	got, _ := e.create(owner, a)
	if got.Target.Kind != harnessv1.AgentKind_AGENT_KIND_TEAM {
		t.Errorf("kind = %v", got.Target.Kind)
	}
	// Editing the target to the generic agent is refused too.
	got.Target = &harnessv1.AgentTarget{Name: generic.DefaultAgent.Name}
	if _, err := e.svc.Update(ctx, owner, got); !errors.Is(err, ErrInvalid) {
		t.Errorf("update to the generic agent: %v", err)
	}
	// A model cannot be a target: the type has no room for one, and a run whose target went away fails clearly (below).
}

func TestCRUDIsOwnerScoped(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	alice, bob := e.user("alice"), e.user("bob")
	a, _ := e.create(alice, schedule24("daily", "0 9 * * *", "Europe/Bucharest"))
	if a.Policy != harnessv1.AutomationPolicy_AUTOMATION_POLICY_READ_ONLY || a.GetSchedule().GetTimeZone() != "Europe/Bucharest" {
		t.Fatalf("created = %v", a)
	}
	id := uuidOf(t, a.Id)

	if _, err := e.svc.Get(ctx, bob, id); err != ErrNotFound {
		t.Errorf("bob read alice's automation: %v", err)
	}
	if list, _ := e.svc.List(ctx, bob, 50, 0); len(list) != 0 {
		t.Errorf("bob lists %d automations", len(list))
	}
	if _, err := e.svc.Pause(ctx, bob, id, true); err != ErrNotFound {
		t.Errorf("bob paused it: %v", err)
	}
	if err := e.svc.Delete(ctx, bob, id); err != ErrNotFound {
		t.Errorf("bob deleted it: %v", err)
	}
	if _, err := e.svc.Test(ctx, bob, id, nil); err != ErrNotFound {
		t.Errorf("bob tested it: %v", err)
	}
	if _, err := e.svc.ListRuns(ctx, bob, id, 50, 0, []string{}, pgtype.Timestamptz{}); err != ErrNotFound {
		t.Errorf("bob listed its runs: %v", err)
	}
	bobs := proto.Clone(a).(*harnessv1.Automation)
	bobs.Name = "mine now"
	if _, err := e.svc.Update(ctx, bob, bobs); err != ErrNotFound {
		t.Errorf("bob updated it: %v", err)
	}

	a.Name, a.Continuity, a.NotifyOnlyApprovalOrFailure = "renamed", true, true
	a.Policy = harnessv1.AutomationPolicy_AUTOMATION_POLICY_APPROVAL_REQUIRED
	got, err := e.svc.Update(ctx, alice, a)
	if err != nil || got.Name != "renamed" || !got.Continuity || !got.NotifyOnlyApprovalOrFailure || got.Policy != harnessv1.AutomationPolicy_AUTOMATION_POLICY_APPROVAL_REQUIRED {
		t.Fatalf("update = %v %v", got, err)
	}
	a.Trigger = &harnessv1.Automation_Webhook{Webhook: &harnessv1.WebhookTrigger{}}
	if _, err := e.svc.Update(ctx, alice, a); !errors.Is(err, ErrInvalid) {
		t.Errorf("changing the trigger type: %v", err)
	}
	got, err = e.svc.Pause(ctx, alice, id, true)
	if err != nil || !got.Paused {
		t.Fatalf("pause = %v %v", got, err)
	}
	if err := e.svc.Delete(ctx, alice, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Get(ctx, alice, id); err != ErrNotFound {
		t.Errorf("deleted automation: %v", err)
	}

	for name, bad := range map[string]func(*harnessv1.Automation){
		"empty name":     func(a *harnessv1.Automation) { a.Name = " " },
		"bad template":   func(a *harnessv1.Automation) { a.PromptTemplate = "{{ .x" },
		"empty template": func(a *harnessv1.Automation) { a.PromptTemplate = "" },
		"bad cron": func(a *harnessv1.Automation) {
			a.Trigger = &harnessv1.Automation_Schedule{Schedule: &harnessv1.ScheduleTrigger{Cron: "x"}}
		},
		"no trigger":    func(a *harnessv1.Automation) { a.Trigger = nil },
		"unknown polcy": func(a *harnessv1.Automation) { a.Policy = 99 },
	} {
		a := schedule24("x", "0 9 * * *", "UTC")
		bad(a)
		if _, _, err := e.svc.Create(ctx, alice, a); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestListShowsTheLastRun(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user("owner")
	a, _ := e.create(owner, webhookAuto("alerts"))
	if got, _ := e.svc.Get(ctx, owner, uuidOf(t, a.Id)); got.LastRun != nil {
		t.Fatalf("last run before any run: %v", got.LastRun)
	}
	first, _ := e.svc.Test(ctx, owner, uuidOf(t, a.Id), nil)
	time.Sleep(5 * time.Millisecond)
	second, _ := e.svc.Test(ctx, owner, uuidOf(t, a.Id), nil)
	list, err := e.svc.List(ctx, owner, 50, 0)
	if err != nil || len(list) != 1 || list[0].LastRun.GetId() != second.Id || first.Id == second.Id {
		t.Fatalf("list = %v %v", list, err)
	}
	runs, err := e.svc.ListRuns(ctx, owner, uuidOf(t, a.Id), 50, 0, []string{}, pgtype.Timestamptz{})
	if err != nil || len(runs) != 2 || runs[0].Id != second.Id || runs[0].Target.Name != "sre-team" {
		t.Fatalf("runs = %v %v", runs, err)
	}
}

// ---- runs ------------------------------------------------------------------------------------------------

func TestRunCreatesAChatAsTheOwner(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user("owner")
	a, _ := e.create(owner, webhookAuto("alerts"))
	var runs []db.Run
	for range 2 {
		r, _, err := e.svc.trigger(ctx, mustAutomation(t, e, a.Id), "k-"+uuid.NewString(), "Webhook", []byte(alertmanagerBody))
		if err != nil {
			t.Fatal(err)
		}
		e.execute(r, alertmanagerBody)
		runs = append(runs, e.run(r.ID.Bytes))
	}
	sent := e.runner.sent()
	if len(sent) != 2 {
		t.Fatalf("sent %d turns", len(sent))
	}
	if sent[0].Thread == sent[1].Thread {
		t.Fatal("two runs share a chat, so they would share an A2A context")
	}
	for i, r := range runs {
		turn := sent[i]
		if r.State != runRunning || !r.ThreadID.Valid || fromPG(r.ThreadID) != turn.Thread {
			t.Fatalf("run = %+v", r)
		}
		if turn.Owner != owner.UserID || turn.Token != "token-"+owner.UserID.String() || turn.AgentName != "sre-team" || turn.Agent.Namespace != "ai-agents" {
			t.Errorf("turn = %+v", turn)
		}
		th, err := e.q.GetOwnedThread(ctx, db.GetOwnedThreadParams{ID: r.ThreadID, OwnerID: pg(owner.UserID)})
		if err != nil || th.Origin != "AUTOMATION_RUN" || th.TargetKind != "AGENT" || th.AgentName.String != "sre-team" || !th.TargetLocked || th.Title != "alerts" {
			t.Fatalf("thread = %+v %v", th, err)
		}
		msgs, _ := e.q.ListThreadMessages(ctx, r.ThreadID)
		if len(msgs) != 1 || msgs[0].Author != "USER" || messageText(msgs[0].ContentParts) != turn.Text {
			t.Fatalf("messages = %+v", msgs)
		}
		// The chat is the run's chat for the Inbox and the chat view.
		chat, err := e.q.GetOwnedChat(ctx, db.GetOwnedChatParams{ID: r.ThreadID, OwnerID: pg(owner.UserID)})
		if err != nil || chat.AutomationID != a.Id {
			t.Fatalf("chat = %+v %v", chat, err)
		}
	}
	// A repeat of the same job (River retried after a crash) does nothing.
	e.execute(runs[0], alertmanagerBody)
	if len(e.runner.sent()) != 2 {
		t.Fatal("a repeated job sent the prompt again")
	}
}

func mustAutomation(t *testing.T, e *env, id string) db.Automation {
	t.Helper()
	a, err := e.q.GetAutomation(context.Background(), pg(uuidOf(t, id)))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRunFailsClearlyWithoutASession(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner")
	a, _ := e.create(owner, webhookAuto("alerts"))
	e.tokens.err[owner.UserID] = errNoSession
	r, _, err := e.svc.trigger(context.Background(), mustAutomation(t, e, a.Id), "k", "Webhook", []byte(alertmanagerBody))
	if err != nil {
		t.Fatal(err)
	}
	e.execute(r, alertmanagerBody)
	got := e.run(r.ID.Bytes)
	if got.State != runFailed || !strings.Contains(got.Error, "Sign in") || got.ThreadID.Valid || !got.FinishedAt.Valid {
		t.Fatalf("run = %+v", got)
	}
	if len(e.runner.sent()) != 0 {
		t.Fatal("a run without a session reached the agent")
	}
	if n := e.notes.all(); len(n) != 1 || n[0].kind != "failed" || n[0].owner != owner.UserID || !strings.Contains(n[0].title, "alerts") || !strings.Contains(n[0].body, "Sign in") {
		t.Fatalf("notifications = %+v", n)
	}
}

func TestRunFailsWhenTheTemplateOrTargetBreak(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner")
	a, _ := e.create(owner, webhookAuto("alerts"))
	auto := mustAutomation(t, e, a.Id)

	r, _, _ := e.svc.trigger(context.Background(), auto, "k1", "Webhook", []byte(`{nope`))
	e.execute(r, `{nope`)
	if got := e.run(r.ID.Bytes); got.State != runFailed || !strings.Contains(got.Error, "payload") {
		t.Errorf("bad payload: %+v", got)
	}

	// The generic agent became the automation's target behind the API's back (or the agent was deleted).
	if _, err := e.pool.Exec(context.Background(), `UPDATE automations SET target='{"name":"`+generic.DefaultAgent.Name+`"}' WHERE id=$1`, a.Id); err != nil {
		t.Fatal(err)
	}
	r, _, _ = e.svc.trigger(context.Background(), auto, "k2", "Webhook", []byte(emptyAlert))
	e.execute(r, emptyAlert)
	if got := e.run(r.ID.Bytes); got.State != runFailed || !strings.Contains(got.Error, "not available for automations") {
		t.Errorf("generic target: %+v", got)
	}
	if len(e.runner.sent()) != 0 || len(e.notes.all()) != 2 {
		t.Errorf("sent %d, notified %d", len(e.runner.sent()), len(e.notes.all()))
	}
}

func TestRunFailsWhenTheAgentRefusesTheTurn(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner")
	a, _ := e.create(owner, webhookAuto("alerts"))
	e.runner.sendErr = errors.New("gateway 503 at http://internal.example")
	r, _, _ := e.svc.trigger(context.Background(), mustAutomation(t, e, a.Id), "k", "Webhook", []byte(emptyAlert))
	e.execute(r, emptyAlert)
	got := e.run(r.ID.Bytes)
	if got.State != runFailed || got.Error != "The agent could not be started." || strings.Contains(got.Error, "internal") {
		t.Fatalf("run = %+v", got)
	}
	if n := e.notes.all(); len(n) != 1 || n[0].kind != "failed" || n[0].thread != fromPG(got.ThreadID) {
		t.Fatalf("notifications = %+v", n)
	}
}

func TestContinuityCarriesTheLastOutcome(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user("owner")
	def := webhookAuto("alerts")
	def.Continuity = true
	def.PromptTemplate = "Check {{ .what }}"
	a, _ := e.create(owner, def)
	auto := mustAutomation(t, e, a.Id)

	first, _, _ := e.svc.trigger(ctx, auto, "k1", "Webhook", []byte(`{"what":"disk"}`))
	e.execute(first, `{"what":"disk"}`)
	if text := e.runner.sent()[0].Text; text != "Check disk" {
		t.Fatalf("the first run has nothing to continue from: %q", text)
	}
	// The first run answers and finishes.
	th := fromPG(e.run(first.ID.Bytes).ThreadID)
	answer := strings.Repeat("x", 3000) + " ROOT CAUSE: the disk is full."
	if _, err := e.q.CreateMessage(ctx, db.CreateMessageParams{ThreadID: pg(th), Author: "AGENT", ContentParts: []byte(`[{"text":` + jsonString(answer) + `}]`)}); err != nil {
		t.Fatal(err)
	}
	e.svc.TaskUpdated(ctx, a2a.TaskInfo{Owner: owner.UserID, Thread: th, State: sdk.TaskStateCompleted})

	// A test run in between does not count as "the previous run".
	test, _ := e.svc.Test(ctx, owner, uuidOf(t, a.Id), mustStruct(t, `{"what":"ignored"}`))
	e.execute(runOf2(t, e, test.Id), `{"what":"ignored"}`)
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET state='SUCCEEDED',finished_at=now() WHERE id=$1", test.Id); err != nil {
		t.Fatal(err)
	}

	time.Sleep(5 * time.Millisecond)
	second, _, _ := e.svc.trigger(ctx, auto, "k2", "Webhook", []byte(`{"what":"memory"}`))
	e.execute(second, `{"what":"memory"}`)
	text := e.runner.sent()[2].Text
	if !strings.HasSuffix(text, "---\n\nCheck memory") || !strings.Contains(text, "previous run (succeeded)") || !strings.Contains(text, "ROOT CAUSE: the disk is full.") {
		t.Fatalf("second prompt = %q", text)
	}
	if strings.Contains(text, strings.Repeat("x", 1600)) || strings.Contains(text, "ignored") {
		t.Fatalf("the summary is not truncated, or took the test run: %d chars", len(text))
	}
	// A fresh chat each time: the context is never reused.
	if t1, t2 := e.runner.sent()[0].Thread, e.runner.sent()[2].Thread; t1 == t2 {
		t.Fatal("continuity reused the chat")
	}

	// Without continuity the previous outcome is not carried.
	a.Continuity = false
	if _, err := e.svc.Update(ctx, owner, a); err != nil {
		t.Fatal(err)
	}
	third, _, _ := e.svc.trigger(ctx, mustAutomation(t, e, a.Id), "k3", "Webhook", []byte(`{"what":"cpu"}`))
	e.execute(third, `{"what":"cpu"}`)
	if text := e.runner.sent()[3].Text; text != "Check cpu" {
		t.Fatalf("third prompt = %q", text)
	}
}

func jsonString(s string) string {
	b, _ := structpb.NewStringValue(s).MarshalJSON()
	return string(b)
}

func mustStruct(t *testing.T, s string) []byte {
	t.Helper()
	return []byte(s)
}

func runOf2(t *testing.T, e *env, id string) db.Run {
	t.Helper()
	r, err := e.q.GetRun(context.Background(), pg(uuidOf(t, id)))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// ---- test run --------------------------------------------------------------------------------------------

func TestTestRunIsARealRunThatNeverCountsForIdempotency(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user("owner")
	a, secret := e.create(owner, webhookAuto("alerts"))
	sample := []byte(alertmanagerBody)
	run1, err := e.svc.Test(ctx, owner, uuidOf(t, a.Id), sample)
	if err != nil {
		t.Fatal(err)
	}
	run2, err := e.svc.Test(ctx, owner, uuidOf(t, a.Id), sample)
	if err != nil || run1.Id == run2.Id {
		t.Fatalf("two tests with one payload must be two runs: %v %v", run2, err)
	}
	if run1.TriggerDescription != "Test run" || run1.State != harnessv1.TaskState_TASK_STATE_SUBMITTED {
		t.Fatalf("run = %v", run1)
	}
	e.execute(runOf2(t, e, run1.Id), alertmanagerBody)
	if sent := e.runner.sent(); len(sent) != 1 || !strings.Contains(sent[0].Text, "HighCPU") || sent[0].Owner != owner.UserID {
		t.Fatalf("sent = %+v", sent)
	}
	// The same payload from a real sender still starts its own run: the tests did not use up its key.
	h := &hook{e: e, id: a.Id, secret: secret, owner: owner}
	if w := h.post(h.id, alertmanagerBody, bearer(h)); w.Code != 202 {
		t.Fatalf("real delivery after tests: %d %s", w.Code, w.Body)
	}
	if n := len(e.runs(a.Id)); n != 3 {
		t.Fatalf("runs = %d", n)
	}
	// A schedule's test run fills the template from the current time.
	cron, _ := e.create(owner, schedule24("daily", "0 9 * * *", "Europe/Bucharest"))
	r, err := e.svc.Test(ctx, owner, uuidOf(t, cron.Id), nil)
	if err != nil {
		t.Fatal(err)
	}
	row := runOf2(t, e, r.Id)
	if !strings.HasPrefix(row.TriggerKey, testKeyPrefix) {
		t.Fatalf("key = %q", row.TriggerKey)
	}
	e.execute(row, `{"scheduledDate":"2026-12-12","timeZone":"Europe/Bucharest"}`)
}

// ---- policy ----------------------------------------------------------------------------------------------

type fakeResponder struct {
	mu        sync.Mutex
	decisions [][]a2a.ToolDecision
	cancels   int
}

func (f *fakeResponder) RespondToolApproval(_ context.Context, _, _ uuid.UUID, _, _ string, d []a2a.ToolDecision) (*a2a.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decisions = append(f.decisions, d)
	return nil, nil
}

func (f *fakeResponder) RespondAskUser(context.Context, uuid.UUID, uuid.UUID, string, string, string, [][]string) (*a2a.Run, error) {
	return nil, nil
}

func (f *fakeResponder) Cancel(context.Context, uuid.UUID, uuid.UUID, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels++
	return nil
}

type approvalNotes struct {
	mu    sync.Mutex
	owner []uuid.UUID
}

func (n *approvalNotes) ApprovalNeeded(_ context.Context, owner, _, _ uuid.UUID, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.owner = append(n.owner, owner)
	return nil
}

type policyEnv struct {
	*env
	approvals *approvals.Service
	responder *fakeResponder
	notified  *approvalNotes
	module    *Module
}

func newPolicyEnv(t *testing.T) *policyEnv {
	e := newEnv(t)
	p := &policyEnv{env: e, responder: &fakeResponder{}, notified: &approvalNotes{}}
	p.module = &Module{svc: e.svc}
	p.approvals = approvals.New(approvals.Config{Pool: e.pool, Responder: func() approvals.Responder { return p.responder },
		Notifier: p.module.ApprovalNotifier(p.notified), Now: e.clock})
	e.svc.cfg.Approvals = func() Approvals { return p.approvals }
	return p
}

// pause starts a run of the automation and has its task pause for a tool approval; it returns the run's chat.
func (p *policyEnv) pause(owner Identity, a *harnessv1.Automation, kind harnessv1.ApprovalKind) uuid.UUID {
	p.t.Helper()
	ctx := context.Background()
	r, _, err := p.svc.trigger(ctx, mustAutomation(p.t, p.env, a.Id), "k-"+uuid.NewString(), "Webhook", []byte(alertmanagerBody))
	if err != nil {
		p.t.Fatal(err)
	}
	p.execute(r, alertmanagerBody)
	thread := fromPG(p.run(r.ID.Bytes).ThreadID)
	taskID := "task-" + uuid.NewString()
	if _, err := p.q.CreateTask(ctx, db.CreateTaskParams{OwnerID: pg(owner.UserID), ThreadID: pg(thread), A2aTaskID: taskID, A2aContextID: "ctx", State: "WORKING"}); err != nil {
		p.t.Fatal(err)
	}
	info := a2a.TaskInfo{Owner: owner.UserID, Thread: thread, TaskID: taskID, ContextID: "ctx", State: sdk.TaskStateInputRequired, Agent: a2a.AgentRef{Name: "sre-team"},
		Pause: &a2a.Pause{Kind: kind, Tools: []*harnessv1.ApprovalTool{{Id: "t1", Name: "kubectl_delete"}}, Questions: []*harnessv1.ApprovalQuestion{{Question: "Which one?"}}, RequestID: "req"}}
	// The tracker calls its observers in registration order: approvals first, then automations.
	p.approvals.TaskUpdated(ctx, info)
	p.svc.TaskUpdated(ctx, info)
	return thread
}

func (p *policyEnv) approvalStates(thread uuid.UUID, owner Identity) []harnessv1.ApprovalState {
	p.t.Helper()
	list, _, err := p.approvals.List(context.Background(), approvals.Identity{UserID: owner.UserID}, approvals.ListOptions{Chat: &thread, IncludeDecided: true, Limit: 10})
	if err != nil {
		p.t.Fatal(err)
	}
	var out []harnessv1.ApprovalState
	for _, a := range list {
		out = append(out, a.State)
	}
	return out
}

func TestReadOnlyPolicyRejectsApprovals(t *testing.T) {
	p := newPolicyEnv(t)
	owner := p.user("owner")
	a, _ := p.create(owner, schedule24("report", "0 9 * * *", "UTC")) // READ_ONLY
	thread := p.pause(owner, a, harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL)

	if r, _ := p.q.GetRunByThread(context.Background(), pg(thread)); r.State != runWaiting {
		t.Fatalf("run = %+v", r)
	}
	if n := p.jobCount("automations.read_only"); n != 1 {
		t.Fatalf("policy jobs = %d", n)
	}
	if len(p.notified.owner) != 0 {
		t.Fatal("the owner was woken for an approval that is rejected at once")
	}
	again, err := p.svc.enforcePolicy(context.Background(), owner.UserID, thread, p.clock())
	if err != nil || again {
		t.Fatalf("enforce: %v %v", again, err)
	}
	if got := p.approvalStates(thread, owner); len(got) != 1 || got[0] != harnessv1.ApprovalState_APPROVAL_STATE_REJECTED {
		t.Fatalf("approvals = %v", got)
	}
	p.responder.mu.Lock()
	defer p.responder.mu.Unlock()
	if len(p.responder.decisions) != 1 || p.responder.decisions[0][0].Approved || !strings.Contains(p.responder.decisions[0][0].Reason, "read-only") {
		t.Fatalf("decisions sent to the agent = %+v", p.responder.decisions)
	}
}

func TestReadOnlyPolicyCancelsAskUserPauses(t *testing.T) {
	p := newPolicyEnv(t)
	owner := p.user("owner")
	a, _ := p.create(owner, schedule24("report", "0 9 * * *", "UTC"))
	thread := p.pause(owner, a, harnessv1.ApprovalKind_APPROVAL_KIND_ASK_USER)
	if _, err := p.svc.enforcePolicy(context.Background(), owner.UserID, thread, p.clock()); err != nil {
		t.Fatal(err)
	}
	if got := p.approvalStates(thread, owner); len(got) != 1 || got[0] != harnessv1.ApprovalState_APPROVAL_STATE_CANCELED || p.responder.cancels != 1 {
		t.Fatalf("approvals = %v, cancels = %d", got, p.responder.cancels)
	}
}

func TestReadOnlyPolicyWaitsForTheApprovalToAppear(t *testing.T) {
	p := newPolicyEnv(t)
	owner := p.user("owner")
	a, _ := p.create(owner, schedule24("report", "0 9 * * *", "UTC"))
	thread := p.pause(owner, a, harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL)
	if _, err := p.pool.Exec(context.Background(), "DELETE FROM approvals"); err != nil {
		t.Fatal(err)
	}
	if again, err := p.svc.enforcePolicy(context.Background(), owner.UserID, thread, p.clock()); err != nil || !again {
		t.Fatalf("a missing approval should be looked for again: %v %v", again, err)
	}
	if again, err := p.svc.enforcePolicy(context.Background(), owner.UserID, thread, p.clock().Add(-time.Hour)); err != nil || again {
		t.Fatalf("it must give up after a while: %v %v", again, err)
	}
}

func autoApprove(name string) *harnessv1.Automation {
	a := schedule24(name, "0 9 * * *", "UTC")
	a.Policy = harnessv1.AutomationPolicy_AUTOMATION_POLICY_AUTO_APPROVE
	return a
}

func TestAutoApprovePolicyApprovesToolApprovals(t *testing.T) {
	p := newPolicyEnv(t)
	owner := p.user("owner")
	a, _ := p.create(owner, autoApprove("yolo"))
	if a.Policy != harnessv1.AutomationPolicy_AUTOMATION_POLICY_AUTO_APPROVE {
		t.Fatalf("policy = %v", a.Policy)
	}
	thread := p.pause(owner, a, harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL)
	if n := p.jobCount("automations.read_only"); n != 1 {
		t.Fatalf("policy jobs = %d", n)
	}
	if len(p.notified.owner) != 0 {
		t.Fatal("the owner was woken for an approval that is approved at once")
	}
	if again, err := p.svc.enforcePolicy(context.Background(), owner.UserID, thread, p.clock()); err != nil || again {
		t.Fatalf("enforce: %v %v", again, err)
	}
	if got := p.approvalStates(thread, owner); len(got) != 1 || got[0] != harnessv1.ApprovalState_APPROVAL_STATE_APPROVED {
		t.Fatalf("approvals = %v", got)
	}
	p.responder.mu.Lock()
	if len(p.responder.decisions) != 1 || !p.responder.decisions[0][0].Approved || p.responder.decisions[0][0].ID != "t1" {
		t.Fatalf("decisions sent to the agent = %+v", p.responder.decisions)
	}
	p.responder.mu.Unlock()

	// The audit entry names the policy as the decider; the chat's card carries the reason.
	var details string
	err := p.pool.QueryRow(context.Background(), `SELECT details::text FROM audit_log WHERE action='approval.approve'`).Scan(&details)
	if err != nil || !strings.Contains(details, `"via": "automation:`+a.Id+` auto-approve"`) {
		t.Fatalf("audit = %q %v", details, err)
	}
	list, _, _ := p.approvals.List(context.Background(), approvals.Identity{UserID: owner.UserID}, approvals.ListOptions{Chat: &thread, IncludeDecided: true, Limit: 10})
	if len(list) != 1 || list[0].DecisionReason != autoApproveNote {
		t.Fatalf("decision reason = %+v", list)
	}

	// Kagent resumes the task; the run finishes as usual and the owner hears about it.
	p.svc.TaskUpdated(context.Background(), a2a.TaskInfo{Owner: owner.UserID, Thread: thread, State: sdk.TaskStateCompleted})
	if r, _ := p.q.GetRunByThread(context.Background(), pg(thread)); r.State != runSucceeded {
		t.Fatalf("run = %+v", r)
	}
}

func TestAutoApprovePolicyCancelsAskUserPauses(t *testing.T) {
	p := newPolicyEnv(t)
	owner := p.user("owner")
	a, _ := p.create(owner, autoApprove("yolo"))
	thread := p.pause(owner, a, harnessv1.ApprovalKind_APPROVAL_KIND_ASK_USER)
	if len(p.notified.owner) != 0 {
		t.Fatal("the owner was woken for a pause that is cancelled at once")
	}
	if _, err := p.svc.enforcePolicy(context.Background(), owner.UserID, thread, p.clock()); err != nil {
		t.Fatal(err)
	}
	if got := p.approvalStates(thread, owner); len(got) != 1 || got[0] != harnessv1.ApprovalState_APPROVAL_STATE_CANCELED || p.responder.cancels != 1 || len(p.responder.decisions) != 0 {
		t.Fatalf("approvals = %v, cancels = %d", got, p.responder.cancels)
	}
	// The cancellation is the policy's doing too, and the audit says so.
	var details string
	err := p.pool.QueryRow(context.Background(), `SELECT details::text FROM audit_log WHERE action='approval.cancel'`).Scan(&details)
	if err != nil || !strings.Contains(details, `"via": "automation:`+a.Id+` auto-approve"`) {
		t.Fatalf("audit = %q %v", details, err)
	}
}

func TestPolicyJobQueuesOnlyForPausesOfGoingRuns(t *testing.T) {
	p := newPolicyEnv(t)
	owner := p.user("owner")
	a, _ := p.create(owner, autoApprove("yolo"))
	thread := p.pause(owner, a, harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL)
	if n := p.jobCount("automations.read_only"); n != 1 {
		t.Fatalf("policy jobs after the pause = %d", n)
	}
	// Later task updates of the run are not pauses and queue no policy work.
	for _, s := range []sdk.TaskState{sdk.TaskStateWorking, sdk.TaskStateCompleted} {
		p.svc.TaskUpdated(context.Background(), a2a.TaskInfo{Owner: owner.UserID, Thread: thread, State: s})
	}
	if n := p.jobCount("automations.read_only"); n != 1 {
		t.Fatalf("policy jobs after later updates = %d", n)
	}
}

func TestAutoApproveStopsWhenTheOwnerContinuesTheChat(t *testing.T) {
	p := newPolicyEnv(t)
	owner := p.user("owner")
	a, _ := p.create(owner, autoApprove("yolo"))
	thread := p.pause(owner, a, harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL)
	if !p.svc.AutoDecidedThread(context.Background(), thread) {
		t.Fatal("a waiting auto-approve run decides its own approvals")
	}
	if _, err := p.svc.enforcePolicy(context.Background(), owner.UserID, thread, p.clock()); err != nil {
		t.Fatal(err)
	}
	p.svc.TaskUpdated(context.Background(), a2a.TaskInfo{Owner: owner.UserID, Thread: thread, State: sdk.TaskStateCompleted})
	if p.svc.AutoDecidedThread(context.Background(), thread) {
		t.Fatal("an ended run no longer decides approvals")
	}

	// The owner continues the chat by hand and the agent pauses again: this approval is the owner's to decide.
	ctx := context.Background()
	taskID := "task-" + uuid.NewString()
	if _, err := p.q.CreateTask(ctx, db.CreateTaskParams{OwnerID: pg(owner.UserID), ThreadID: pg(thread), A2aTaskID: taskID, A2aContextID: "ctx", State: "WORKING"}); err != nil {
		t.Fatal(err)
	}
	p.approvals.TaskUpdated(ctx, a2a.TaskInfo{Owner: owner.UserID, Thread: thread, TaskID: taskID, ContextID: "ctx", State: sdk.TaskStateInputRequired, Agent: a2a.AgentRef{Name: "sre-team"},
		Pause: &a2a.Pause{Kind: harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL, Tools: []*harnessv1.ApprovalTool{{Id: "t2", Name: "kubectl_delete"}}, RequestID: "req2"}})
	p.svc.TaskUpdated(ctx, a2a.TaskInfo{Owner: owner.UserID, Thread: thread, State: sdk.TaskStateInputRequired})
	if n := p.jobCount("automations.read_only"); n != 1 {
		t.Fatalf("policy jobs = %d, the manual turn must not queue policy work", n)
	}
	if again, err := p.svc.enforcePolicy(ctx, owner.UserID, thread, p.clock()); err != nil || again {
		t.Fatalf("enforce after the run ended: %v %v", again, err)
	}
	states := p.approvalStates(thread, owner)
	var pending, approved int
	for _, s := range states {
		switch s {
		case harnessv1.ApprovalState_APPROVAL_STATE_PENDING:
			pending++
		case harnessv1.ApprovalState_APPROVAL_STATE_APPROVED:
			approved++
		}
	}
	if len(states) != 2 || pending != 1 || approved != 1 {
		t.Fatalf("approvals = %v, the manual turn's approval must stay pending", states)
	}
	// And its notification reaches the owner: the policy is no longer deciding for them.
	p.notified.mu.Lock()
	defer p.notified.mu.Unlock()
	if len(p.notified.owner) != 1 {
		t.Fatalf("owner notifications = %d, want the manual turn's approval to wake them", len(p.notified.owner))
	}
}

func TestPolicyJobLeavesApprovalRequiredRunsAlone(t *testing.T) {
	p := newPolicyEnv(t)
	owner := p.user("owner")
	a, _ := p.create(owner, webhookAuto("alerts"))
	thread := p.pause(owner, a, harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL)
	if again, err := p.svc.enforcePolicy(context.Background(), owner.UserID, thread, p.clock()); err != nil || again {
		t.Fatalf("enforce: %v %v", again, err)
	}
	if got := p.approvalStates(thread, owner); len(got) != 1 || got[0] != harnessv1.ApprovalState_APPROVAL_STATE_PENDING || len(p.responder.decisions) != 0 {
		t.Fatalf("approvals = %v", got)
	}
}

func TestApprovalRequiredPolicySendsApprovalsToTheOwner(t *testing.T) {
	p := newPolicyEnv(t)
	owner, admin := p.user("owner"), p.user("admin")
	admin.IsAdmin = true
	a, _ := p.create(owner, webhookAuto("alerts")) // APPROVAL_REQUIRED
	thread := p.pause(owner, a, harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL)

	if n := p.jobCount("automations.read_only"); n != 0 {
		t.Fatalf("the approval policy queued %d enforcement jobs", n)
	}
	if got := p.approvalStates(thread, owner); len(got) != 1 || got[0] != harnessv1.ApprovalState_APPROVAL_STATE_PENDING {
		t.Fatalf("approvals = %v", got)
	}
	if len(p.notified.owner) != 1 || p.notified.owner[0] != owner.UserID {
		t.Fatalf("approval notifications went to %v", p.notified.owner)
	}
	list, _, _ := p.approvals.List(context.Background(), approvals.Identity{UserID: owner.UserID}, approvals.ListOptions{Limit: 10})
	if len(list) != 1 {
		t.Fatalf("the owner's inbox has %d approvals", len(list))
	}
	if other, _, _ := p.approvals.List(context.Background(), approvals.Identity{UserID: admin.UserID, IsAdmin: true}, approvals.ListOptions{Limit: 10}); len(other) != 0 {
		t.Fatal("the approval shows in someone else's inbox")
	}
	id := uuidOf(t, list[0].Id)
	if _, err := p.approvals.Approve(context.Background(), approvals.Identity{UserID: admin.UserID, IsAdmin: true}, id); err == nil {
		t.Fatal("an administrator approved an automation's change")
	}
	if _, err := p.approvals.Approve(context.Background(), approvals.Identity{UserID: owner.UserID, Token: func() (string, error) { return "t", nil }}, id); err != nil {
		t.Fatal(err)
	}
	// The task continues, and the run follows it.
	p.svc.TaskUpdated(context.Background(), a2a.TaskInfo{Owner: owner.UserID, Thread: thread, State: sdk.TaskStateWorking})
	if r, _ := p.q.GetRunByThread(context.Background(), pg(thread)); r.State != runRunning {
		t.Fatalf("run = %+v", r)
	}
}

// ---- following the task ----------------------------------------------------------------------------------

func TestRunFollowsItsTaskAndNotifies(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user("owner")
	loud, _ := e.create(owner, webhookAuto("loud"))
	quietDef := webhookAuto("quiet")
	quietDef.NotifyOnlyApprovalOrFailure = true
	quiet, _ := e.create(owner, quietDef)

	start := func(a *harnessv1.Automation) (db.Run, uuid.UUID) {
		r, _, _ := e.svc.trigger(ctx, mustAutomation(t, e, a.Id), "k-"+uuid.NewString(), "Webhook", []byte(emptyAlert))
		e.execute(r, emptyAlert)
		return r, fromPG(e.run(r.ID.Bytes).ThreadID)
	}
	update := func(thread uuid.UUID, s sdk.TaskState) {
		e.svc.TaskUpdated(ctx, a2a.TaskInfo{Owner: owner.UserID, Thread: thread, State: s})
	}

	r, th := start(loud)
	update(th, sdk.TaskStateInputRequired)
	if got := e.run(r.ID.Bytes); got.State != runWaiting || got.FinishedAt.Valid {
		t.Fatalf("waiting: %+v", got)
	}
	update(th, sdk.TaskStateWorking)
	update(th, sdk.TaskStateCompleted)
	update(th, sdk.TaskStateCompleted) // a repeated snapshot notifies nothing more
	if got := e.run(r.ID.Bytes); got.State != runSucceeded || !got.FinishedAt.Valid || got.Error != "" {
		t.Fatalf("done: %+v", got)
	}
	if n := e.notes.all(); len(n) != 1 || n[0].kind != "finished" || n[0].thread != th || n[0].owner != owner.UserID {
		t.Fatalf("notifications = %+v", n)
	}
	update(th, sdk.TaskStateFailed) // a run that ended never changes again
	if got := e.run(r.ID.Bytes); got.State != runSucceeded {
		t.Fatalf("an ended run changed: %+v", got)
	}

	// "Only approvals and failures": a finished run is quiet; a failed one is not (the tracker notifies agent
	// failures itself, so this only checks the state and the reason).
	r2, th2 := start(quiet)
	update(th2, sdk.TaskStateCompleted)
	if n := e.notes.all(); len(n) != 1 {
		t.Fatalf("quiet automation notified: %+v", n)
	}
	r3, th3 := start(quiet)
	update(th3, sdk.TaskStateFailed)
	if got := e.run(r3.ID.Bytes); got.State != runFailed || got.Error != agentFailReason {
		t.Fatalf("failed: %+v", got)
	}
	_ = r2

	// A chat that is not a run is ignored.
	e.svc.TaskUpdated(ctx, a2a.TaskInfo{Owner: owner.UserID, Thread: uuid.New(), State: sdk.TaskStateCompleted})
}

// ---- inbox -----------------------------------------------------------------------------------------------

func TestListRunsFiltersByState(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	alice, bob := e.user("alice"), e.user("bob")
	a, _ := e.create(alice, webhookAuto("alerts"))
	b, _ := e.create(bob, webhookAuto("bobs"))
	runs := &Runs{svc: e.svc, identity: func(context.Context) (Identity, error) { return alice, nil }}

	var ids []string
	for range 3 {
		r, _ := e.svc.Test(ctx, alice, uuidOf(t, a.Id), nil)
		ids = append(ids, r.Id)
		time.Sleep(2 * time.Millisecond)
	}
	if _, err := e.svc.Test(ctx, bob, uuidOf(t, b.Id), nil); err != nil {
		t.Fatal(err)
	}
	set := func(id, state string) {
		if _, err := e.pool.Exec(ctx, "UPDATE runs SET state=$2 WHERE id=$1", id, state); err != nil {
			t.Fatal(err)
		}
	}
	set(ids[0], runFailed)
	set(ids[1], runWaiting)

	list := func(state harnessv1.TaskState, size int32, token string) *harnessv1.ListRunsResponse {
		res, err := runs.ListRuns(ctx, connectReq(&harnessv1.ListRunsRequest{State: state, PageSize: size, PageToken: token}))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if got := list(harnessv1.TaskState_TASK_STATE_UNSPECIFIED, 0, ""); len(got.Runs) != 3 || got.Runs[0].Id != ids[2] {
		t.Fatalf("all = %v", got.Runs)
	}
	for state, want := range map[harnessv1.TaskState]string{
		harnessv1.TaskState_TASK_STATE_FAILED: ids[0], harnessv1.TaskState_TASK_STATE_INPUT_REQUIRED: ids[1], harnessv1.TaskState_TASK_STATE_SUBMITTED: ids[2],
	} {
		if got := list(state, 0, ""); len(got.Runs) != 1 || got.Runs[0].Id != want || got.Runs[0].State != state {
			t.Errorf("%v = %v", state, got.Runs)
		}
	}
	if got := list(harnessv1.TaskState_TASK_STATE_COMPLETED, 0, ""); len(got.Runs) != 0 {
		t.Errorf("completed = %v", got.Runs)
	}
	p1 := list(harnessv1.TaskState_TASK_STATE_UNSPECIFIED, 2, "")
	p2 := list(harnessv1.TaskState_TASK_STATE_UNSPECIFIED, 2, p1.NextPageToken)
	if len(p1.Runs) != 2 || p1.NextPageToken == "" || len(p2.Runs) != 1 || p2.Runs[0].Id != ids[0] || p2.NextPageToken != "" {
		t.Fatalf("pages = %v / %v", p1.Runs, p2.Runs)
	}
}

func TestCancelRun(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, other := e.user("owner"), e.user("other")
	admin := e.user("admin")
	admin.IsAdmin = true
	a, _ := e.create(owner, webhookAuto("alerts"))

	// A queued run never starts.
	queued, _ := e.svc.Test(ctx, owner, uuidOf(t, a.Id), nil)
	if _, err := e.svc.CancelRun(ctx, other, uuidOf(t, queued.Id)); err != ErrNotFound {
		t.Fatalf("another user canceled it: %v", err)
	}
	got, err := e.svc.CancelRun(ctx, owner, uuidOf(t, queued.Id))
	if err != nil || got.State != harnessv1.TaskState_TASK_STATE_CANCELED || got.FinishedAt == nil {
		t.Fatalf("cancel queued: %v %v", got, err)
	}
	e.execute(runOf2(t, e, queued.Id), emptyAlert)
	if len(e.runner.sent()) != 0 || runOf2(t, e, queued.Id).ThreadID.Valid {
		t.Fatal("a canceled run still started")
	}

	// A started run has its task canceled at the agent, by its owner or by an administrator.
	for _, who := range []Identity{owner, admin} {
		r, _ := e.svc.Test(ctx, owner, uuidOf(t, a.Id), nil)
		e.execute(runOf2(t, e, r.Id), emptyAlert)
		thread := fromPG(runOf2(t, e, r.Id).ThreadID)
		who.Token = func() (string, error) { return "tok", nil }
		got, err := e.svc.CancelRun(ctx, who, uuidOf(t, r.Id))
		if err != nil || got.State != harnessv1.TaskState_TASK_STATE_CANCELED || got.ChatId != thread.String() {
			t.Fatalf("cancel started: %v %v", got, err)
		}
		if c := e.runner.canceled; len(c) == 0 || c[len(c)-1] != thread {
			t.Fatalf("the agent was not told to cancel: %v", c)
		}
		// Canceling again changes nothing.
		again, err := e.svc.CancelRun(ctx, who, uuidOf(t, r.Id))
		if err != nil || again.State != harnessv1.TaskState_TASK_STATE_CANCELED {
			t.Fatalf("second cancel: %v %v", again, err)
		}
	}

	// A task that already finished at the agent is no obstacle; an agent that cannot be reached is.
	r, _ := e.svc.Test(ctx, owner, uuidOf(t, a.Id), nil)
	e.execute(runOf2(t, e, r.Id), emptyAlert)
	e.runner.cancel = a2a.ErrNotFound
	if got, err := e.svc.CancelRun(ctx, owner, uuidOf(t, r.Id)); err != nil || got.State != harnessv1.TaskState_TASK_STATE_CANCELED {
		t.Fatalf("task already gone: %v %v", got, err)
	}
	r, _ = e.svc.Test(ctx, owner, uuidOf(t, a.Id), nil)
	e.execute(runOf2(t, e, r.Id), emptyAlert)
	e.runner.cancel = errors.New("gateway down")
	if _, err := e.svc.CancelRun(ctx, owner, uuidOf(t, r.Id)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unreachable agent: %v", err)
	}
	if runOf2(t, e, r.Id).State == runCanceled {
		t.Fatal("the run was marked canceled although the agent was not told")
	}

	// A finished run is returned as it is.
	done, _ := e.svc.Test(ctx, owner, uuidOf(t, a.Id), nil)
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET state='SUCCEEDED',finished_at=now() WHERE id=$1", done.Id); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.CancelRun(ctx, owner, uuidOf(t, done.Id)); err != nil || got.State != harnessv1.TaskState_TASK_STATE_COMPLETED {
		t.Fatalf("cancel finished: %v %v", got, err)
	}
	if _, err := e.svc.CancelRun(ctx, owner, uuid.New()); err != ErrNotFound {
		t.Fatalf("unknown run: %v", err)
	}
}

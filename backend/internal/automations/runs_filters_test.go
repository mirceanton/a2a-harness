package automations

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// startRun creates a test run and executes it, returning its id and chat.
func startRun(t *testing.T, e *env, who Identity, automation string) (string, uuid.UUID) {
	t.Helper()
	r, err := e.svc.Test(context.Background(), who, uuidOf(t, automation), nil)
	if err != nil {
		t.Fatal(err)
	}
	e.execute(runOf2(t, e, r.Id), emptyAlert)
	return r.Id, fromPG(runOf2(t, e, r.Id).ThreadID)
}

func TestRunActiveSecondsExcludesApprovalWaits(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user("owner")
	a, _ := e.create(owner, webhookAuto("alerts"))
	r1, th1 := startRun(t, e, owner, a.Id)
	r2, _ := startRun(t, e, owner, a.Id)
	r3, _ := startRun(t, e, owner, a.Id) // never finishes: no active time yet

	base := at(0)
	finish := func(id string, started, finished time.Time) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, "UPDATE runs SET state='SUCCEEDED',started_at=$2,finished_at=$3 WHERE id=$1", id, started, finished); err != nil {
			t.Fatal(err)
		}
	}
	finish(r1, base, base.Add(120*time.Second))
	finish(r2, base.Add(200*time.Second), base.Add(230*time.Second))

	// Three approvals on r1's chat: two overlap (10..40 and 20..50 merge to 10..50), one is separate (70..90).
	var taskID uuid.UUID
	if err := e.pool.QueryRow(ctx,
		`INSERT INTO tasks (owner_id,thread_id,a2a_task_id,a2a_context_id,state) VALUES ($1,$2,$3,$4,'COMPLETED') RETURNING id`,
		owner.UserID, th1, "task-"+uuid.NewString(), "ctx-"+uuid.NewString()).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	approval := func(fp string, created, decided time.Time, state string) {
		t.Helper()
		if _, err := e.pool.Exec(ctx,
			`INSERT INTO approvals (task_id,owner_id,requesting_agent,state,expires_at,created_at,decided_at,fingerprint)
			 VALUES ($1,$2,'sre-team',$3,$4,$5,$6,$7)`,
			taskID, owner.UserID, state, created.Add(24*time.Hour), created, decided, fp); err != nil {
			t.Fatal(err)
		}
	}
	approval("f1", base.Add(10*time.Second), base.Add(40*time.Second), "APPROVED")
	approval("f2", base.Add(20*time.Second), base.Add(50*time.Second), "APPROVED")
	approval("f3", base.Add(70*time.Second), base.Add(90*time.Second), "REJECTED")

	runs := &Runs{svc: e.svc, identity: func(context.Context) (Identity, error) { return owner, nil }}
	res, err := runs.ListRuns(ctx, connectReq(&harnessv1.ListRunsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	active := map[string]int64{}
	for _, r := range res.Runs {
		active[r.Id] = r.ActiveSeconds
	}
	if len(active) != 3 || active[r1] != 60 || active[r2] != 30 || active[r3] != 0 {
		t.Fatalf("active seconds = %v (want %s:60 %s:30 %s:0)", active, r1, r2, r3)
	}

	// The automation-scoped listing computes the same numbers.
	h := &handler{svc: e.svc, identity: func(context.Context) (Identity, error) { return owner, nil }}
	scoped, err := h.ListAutomationRuns(ctx, connectReq(&harnessv1.ListAutomationRunsRequest{AutomationId: a.Id}))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range scoped.Runs {
		if r.ActiveSeconds != active[r.Id] {
			t.Fatalf("scoped active seconds for %s = %d, want %d", r.Id, r.ActiveSeconds, active[r.Id])
		}
	}
}

func TestListRunsFiltersByDateAndChat(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user("owner")
	a, _ := e.create(owner, webhookAuto("alerts"))
	r1, th1 := startRun(t, e, owner, a.Id)
	r2, _ := startRun(t, e, owner, a.Id)
	base := at(0)
	for id, started := range map[string]time.Time{r1: base, r2: base.Add(200 * time.Second)} {
		if _, err := e.pool.Exec(ctx, "UPDATE runs SET started_at=$2 WHERE id=$1", id, started); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.pool.Exec(ctx, "UPDATE runs SET state='FAILED' WHERE id=$1", r1); err != nil {
		t.Fatal(err)
	}

	runs := &Runs{svc: e.svc, identity: func(context.Context) (Identity, error) { return owner, nil }}
	list := func(req *harnessv1.ListRunsRequest) []*harnessv1.Run {
		t.Helper()
		res, err := runs.ListRuns(ctx, connectReq(req))
		if err != nil {
			t.Fatal(err)
		}
		return res.Runs
	}
	if got := list(&harnessv1.ListRunsRequest{StartedAfter: timestamppb.New(base.Add(100 * time.Second))}); len(got) != 1 || got[0].Id != r2 {
		t.Fatalf("started_after = %v", got)
	}
	if got := list(&harnessv1.ListRunsRequest{ChatId: th1.String()}); len(got) != 1 || got[0].Id != r1 || got[0].ChatId != th1.String() {
		t.Fatalf("chat filter = %v", got)
	}
	if got := list(&harnessv1.ListRunsRequest{ChatId: uuid.NewString()}); len(got) != 0 {
		t.Fatalf("unknown chat = %v", got)
	}
	if _, err := runs.ListRuns(ctx, connectReq(&harnessv1.ListRunsRequest{ChatId: "not-a-uuid"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad chat id: %v", err)
	}
	if got := list(&harnessv1.ListRunsRequest{State: harnessv1.TaskState_TASK_STATE_FAILED, StartedAfter: timestamppb.New(base)}); len(got) != 1 || got[0].Id != r1 {
		t.Fatalf("state + date = %v", got)
	}

	// The automation-scoped listing takes the same filters.
	h := &handler{svc: e.svc, identity: func(context.Context) (Identity, error) { return owner, nil }}
	scoped, err := h.ListAutomationRuns(ctx, connectReq(&harnessv1.ListAutomationRunsRequest{
		AutomationId: a.Id, State: harnessv1.TaskState_TASK_STATE_FAILED, StartedAfter: timestamppb.New(base.Add(100 * time.Second)),
	}))
	if err != nil || len(scoped.Runs) != 0 {
		t.Fatalf("scoped state + date = %v %v", scoped.Runs, err)
	}
	scoped, err = h.ListAutomationRuns(ctx, connectReq(&harnessv1.ListAutomationRunsRequest{
		AutomationId: a.Id, State: harnessv1.TaskState_TASK_STATE_FAILED, StartedAfter: timestamppb.New(base),
	}))
	if err != nil || len(scoped.Runs) != 1 || scoped.Runs[0].Id != r1 {
		t.Fatalf("scoped failed = %v %v", scoped.Runs, err)
	}
}

func TestGetRunIsOwnerScoped(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, other := e.user("owner"), e.user("other")
	a, _ := e.create(owner, webhookAuto("alerts"))
	id, th := startRun(t, e, owner, a.Id)

	as := func(who Identity) *Runs {
		return &Runs{svc: e.svc, identity: func(context.Context) (Identity, error) { return who, nil }}
	}
	got, err := as(owner).GetRun(ctx, connectReq(&harnessv1.GetRunRequest{RunId: id}))
	if err != nil || got.Run.Id != id || got.Run.ChatId != th.String() || got.Run.AutomationId != a.Id || got.Run.State != harnessv1.TaskState_TASK_STATE_WORKING {
		t.Fatalf("GetRun = %+v %v", got, err)
	}
	if _, err := as(other).GetRun(ctx, connectReq(&harnessv1.GetRunRequest{RunId: id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("another user's GetRun: %v", err)
	}
	if _, err := as(owner).GetRun(ctx, connectReq(&harnessv1.GetRunRequest{RunId: uuid.NewString()})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("unknown run: %v", err)
	}
	if _, err := as(owner).GetRun(ctx, connectReq(&harnessv1.GetRunRequest{RunId: "not-a-uuid"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("malformed run id: %v", err)
	}
}

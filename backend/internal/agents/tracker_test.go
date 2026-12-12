package agents

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func (e *env) track() {
	e.t.Helper()
	if err := e.svc.Track(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) change(id string) *harnessv1.AgentChange {
	e.t.Helper()
	r, err := e.svc.GetAgentChange(context.Background(), connect.NewRequest(&harnessv1.GetAgentChangeRequest{ChangeId: id}))
	if err != nil {
		e.t.Fatal(err)
	}
	return r.Msg.Change
}

func resolvedRefsFalse(msg string) map[string]any {
	return map[string]any{"type": "ResolvedRefs", "status": "False", "reason": "ReferenceResolutionFailed", "message": msg}
}

func TestCreateGoesFromPROpenThroughMergedToReady(t *testing.T) {
	e := newEnv(t)
	ch, err := e.open(spec(opCreate, agentDef("log-reader", sel("loki", []string{"loki_query_logs"}))))
	if err != nil {
		t.Fatal(err)
	}
	e.track()
	if got := e.change(ch.Id); got.State != "pr_open" {
		t.Fatalf("an open PR stays open: %v", got)
	}

	e.gh.Merge(ch.PrNumber)
	e.track()
	got := e.change(ch.Id)
	if got.State != "merged" || !strings.Contains(got.Message, "Waiting for Flux") {
		t.Fatalf("after the merge: %v", got)
	}
	if _, still := e.gh.Branches[ch.Branch]; still {
		t.Error("the merged branch should be deleted")
	}

	// Flux applied it, but the secret is missing: the ResolvedRefs message is surfaced.
	e.cl.put(t, liveAgent("log-reader", 1, false, true, resolvedRefsFalse(`secret kagent-log-reader-token not found`)))
	e.track()
	got = e.change(ch.Id)
	if got.State != "merged" || got.Message != "ResolvedRefs: secret kagent-log-reader-token not found" || len(got.Conditions) != 2 {
		t.Fatalf("not ready yet: %v", got)
	}
	// The card list shows it with its tooltip text.
	entries, _ := e.cl.cat.List(context.Background(), nil)
	var list []*harnessv1.Agent
	for _, en := range entries {
		list = append(list, en.Proto())
	}
	out, _ := e.svc.Overlay(context.Background(), list)
	for _, a := range out {
		if a.Name == "log-reader" && (a.Change.GetState() != "merged" || a.Change.GetMessage() == "") {
			t.Fatalf("listed change = %v", a.Change)
		}
	}

	// Ready=True on an OLD generation (the spec moved on, status did not) is not ready.
	stale := liveAgent("log-reader", 2, true, true)
	_ = unstructured.SetNestedField(stale.Object, int64(1), "status", "observedGeneration")
	e.cl.put(t, stale)
	e.track()
	if got = e.change(ch.Id); got.State != "merged" {
		t.Fatalf("a stale Ready must not count: %v", got)
	}

	e.cl.put(t, liveAgent("log-reader", 2, true, true))
	e.track()
	got = e.change(ch.Id)
	if got.State != "ready" || got.Message != "" {
		t.Fatalf("ready: %v", got)
	}
	// Ready changes leave the listing: the agent's own status says ready.
	entries, _ = e.cl.cat.List(context.Background(), nil)
	list = nil
	for _, en := range entries {
		list = append(list, en.Proto())
	}
	out, _ = e.svc.Overlay(context.Background(), list)
	for _, a := range out {
		if a.Name == "log-reader" && a.Change != nil {
			t.Fatalf("a finished change is not overlaid: %v", a.Change)
		}
	}
	// The name is free again.
	e.as(e.admin)
	if _, err := e.open(spec(opEdit, agentDef("log-reader"))); err != nil {
		t.Fatalf("a new change for a finished one's name: %v", err)
	}
}

func TestEditIsReadyOnlyOnceTheGenerationMovesOrTheGraceEnds(t *testing.T) {
	e := newEnv(t)
	e.as(e.admin)
	ch, err := e.open(spec(opEdit, agentDef("util-agent", sel("utils", []string{"utils_calculate"}))))
	if err != nil {
		t.Fatal(err)
	}
	e.gh.Merge(ch.PrNumber)
	e.track()
	// The old Agent is still Ready at generation 1: that is not the edit.
	if got := e.change(ch.Id); got.State != "merged" {
		t.Fatalf("before Flux applied the edit: %v", got)
	}
	e.cl.put(t, liveAgent("util-agent", 2, true, true))
	e.track()
	if got := e.change(ch.Id); got.State != "ready" {
		t.Fatalf("after the generation moved: %v", got)
	}

	// An edit that does not change the Agent object (the prompt only) is taken as applied after the grace period.
	ch2, err := e.open(spec(opEdit, agentDef("util-agent", sel("utils", []string{"utils_calculate", "utils_get_current_datetime"}))))
	if err != nil {
		t.Fatal(err)
	}
	e.gh.Merge(ch2.PrNumber)
	e.track()
	if got := e.change(ch2.Id); got.State != "merged" {
		t.Fatalf("right after the merge: %v", got)
	}
	e.clock.advance(editGrace + time.Minute)
	e.track()
	if got := e.change(ch2.Id); got.State != "ready" {
		t.Fatalf("after the grace period: %v", got)
	}
}

func TestMergedButNeverReadyTurnsFailedAndRecovers(t *testing.T) {
	e := newEnv(t)
	ch, err := e.open(spec(opCreate, agentDef("slow")))
	if err != nil {
		t.Fatal(err)
	}
	e.gh.Merge(ch.PrNumber)
	e.track()
	e.cl.put(t, liveAgent("slow", 1, false, true, resolvedRefsFalse("modelConfig slow not found")))
	e.clock.advance(failAfter + time.Minute)
	e.track()
	got := e.change(ch.Id)
	if got.State != "failed" || !strings.Contains(got.Message, "modelConfig slow not found") {
		t.Fatalf("failed: %v", got)
	}
	// A failed change still occupies the listing, so the page can show it.
	out, _ := e.svc.Overlay(context.Background(), nil)
	if len(out) != 1 || out[0].Name != "slow" || out[0].Change.State != "failed" {
		t.Fatalf("listing = %v", out)
	}
	e.cl.put(t, liveAgent("slow", 1, true, true))
	e.track()
	if got = e.change(ch.Id); got.State != "ready" {
		t.Fatalf("it recovered: %v", got)
	}
}

func TestClosedPRIsClosedAndFreesTheName(t *testing.T) {
	e := newEnv(t)
	ch, err := e.open(spec(opCreate, agentDef("rejected")))
	if err != nil {
		t.Fatal(err)
	}
	e.gh.ClosePR(ch.PrNumber)
	e.track()
	got := e.change(ch.Id)
	if got.State != "closed" || !strings.Contains(got.Message, "without merging") {
		t.Fatalf("closed: %v", got)
	}
	if _, still := e.gh.Branches[ch.Branch]; still {
		t.Error("the branch of a closed PR should be deleted")
	}
	if _, err := e.open(spec(opCreate, agentDef("rejected"))); err != nil {
		t.Fatalf("the name must be free again: %v", err)
	}
}

func TestDeleteIsReadyWhenTheAgentIsGone(t *testing.T) {
	e := newEnv(t)
	e.as(e.admin)
	ch, err := e.open(spec(opDelete, &harnessv1.AgentDefinition{Name: "util-agent", Kind: harnessv1.AgentKind_AGENT_KIND_AGENT}))
	if err != nil {
		t.Fatal(err)
	}
	e.gh.Merge(ch.PrNumber)
	e.track()
	if got := e.change(ch.Id); got.State != "merged" || !strings.Contains(got.Message, "remove it") {
		t.Fatalf("the agent still exists: %v", got)
	}
	if err := e.cl.dyn.Resource(gvrAgents).Namespace("ai-agents").Delete(context.Background(), "util-agent", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	e.track()
	if got := e.change(ch.Id); got.State != "ready" || got.Message != "Removed." {
		t.Fatalf("the agent is gone: %v", got)
	}
}

func TestTheJobWorkerRunsTheTracker(t *testing.T) {
	e := newEnv(t)
	ch, err := e.open(spec(opCreate, agentDef("via-job")))
	if err != nil {
		t.Fatal(err)
	}
	e.gh.Merge(ch.PrNumber)
	if err := (&TrackWorker{svc: e.svc}).Work(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := e.change(ch.Id); got.State != "merged" {
		t.Fatalf("state = %v", got)
	}
}

func TestUnknownChangeIsNotFound(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{uuid.NewString()} {
		if _, err := e.svc.GetAgentChange(context.Background(), connect.NewRequest(&harnessv1.GetAgentChangeRequest{ChangeId: id})); code(err) != connect.CodeNotFound {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, err := e.svc.GetAgentChange(context.Background(), connect.NewRequest(&harnessv1.GetAgentChangeRequest{ChangeId: "nope"})); code(err) != connect.CodeInvalidArgument {
		t.Errorf("bad id: %v", err)
	}
	_ = db.AgentChange{}
	_ = pgtype.UUID{}
}

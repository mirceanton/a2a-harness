package a2a

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

var doctor = AgentRef{Namespace: "ai-agents", Name: "cluster-doctor"}

type generatedWriter struct {
	owner, thread uuid.UUID
	calls         int
}

func (w *generatedWriter) SaveGenerated(_ context.Context, owner, thread uuid.UUID, name, mediaType string, data []byte) (*harnessv1.Attachment, error) {
	w.calls++
	if owner != w.owner || thread != w.thread || name != "out.csv" || mediaType != "text/csv" || string(data) != "private-data" {
		return nil, errors.New("wrong run or file")
	}
	return &harnessv1.Attachment{Id: "owned", Name: name, DownloadUrl: "/api/attachments/owned"}, nil
}

func TestGeneratedArtifact(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	files := &generatedWriter{owner: owner, thread: thread}
	k.onStream("SendStreamingMessage", func(_ context.Context, _ *rpcCall, emit func(a2a.Event)) {
		raw := a2a.NewRawPart([]byte("private-data"))
		raw.MediaType = "text/csv"
		art := &a2a.Artifact{ID: "output", Name: "out.csv", Parts: a2a.ContentParts{
			a2a.NewTextPart("Report"), raw, a2a.NewFileURLPart("https://example.org/private", "text/plain"),
		}}
		emit(&a2a.TaskArtifactUpdateEvent{TaskID: "task", ContextID: "ctx", Artifact: art, LastChunk: true})
		emit(&a2a.Task{ID: "task", ContextID: "ctx", Artifacts: []*a2a.Artifact{art}, Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}})
	})
	tr := newTracker(t, d, k.gateway(t), func(o *Options) { o.Files = files })
	ctx := t.Context()
	run, err := tr.Send(ctx, Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "write", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	msgs, err := d.q.ListThreadMessages(ctx, pg(thread))
	if err != nil || len(msgs) != 1 || files.calls != 1 {
		t.Fatalf("messages=%v writes=%d err=%v", msgs, files.calls, err)
	}
	parts := string(msgs[0].ContentParts)
	if !strings.Contains(parts, "/api/attachments/owned") || strings.Contains(parts, "private") {
		t.Fatal(parts)
	}
	events, err := d.store.Events(ctx, thread)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if msg := ev.GetMessageCompleted().GetMessage(); msg != nil && len(msg.GetParts()) == 2 && msg.GetParts()[1].GetFile().GetId() == "owned" {
			return
		}
	}
	t.Fatal("no attachment in streamed completion")
}

func helloKinds() []string {
	return []string{"SUBMITTED", "WORKING", "started:cluster-doctor", "delta:ok", "delta:ok!", "completed:ok", "COMPLETED"}
}

func TestSendStreamsStoresAndKeepsTheContext(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	var n atomic.Int32
	k.onStream("SendStreamingMessage", func(_ context.Context, _ *rpcCall, emit func(a2a.Event)) {
		replay(t, "s1-hello.sse", fmt.Sprintf("task-%d", n.Add(1)), "ctx-1", emit)
	})
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), nil)
	obs := &recorder{}
	tr.AddObserver(obs)
	ctx := context.Background()

	run, err := tr.Send(ctx, Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hello", Token: "tok-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	equal(t, d.eventKinds(t, thread), helloKinds())

	task := d.task(t, owner, thread, "task-1")
	if task.State != "COMPLETED" || task.AgentNamespace != "ai-agents" || task.AgentName != "cluster-doctor" || task.A2aContextID != "ctx-1" {
		t.Fatalf("task row = %+v", task)
	}
	if id, _ := d.store.ContextID(ctx, owner, thread); id != "ctx-1" {
		t.Fatalf("bound context = %q", id)
	}
	msgs, err := d.q.ListThreadMessages(ctx, pg(thread))
	if err != nil || len(msgs) != 1 || msgs[0].Author != "AGENT" || !strings.Contains(strings.ReplaceAll(string(msgs[0].ContentParts), " ", ""), `"text":"ok"`) || msgs[0].A2aTaskID.String != "task-1" {
		t.Fatalf("messages = %+v err %v", msgs, err)
	}

	first := k.callsOf("SendStreamingMessage")[0]
	requireHeaders(t, first, "tok-1")
	if m := first.message(t); m.ContextID != "" || len(m.Extensions) != 1 || m.Extensions[0] != HITLExtension || m.Parts[0].Text() != "hello" {
		t.Fatalf("first message = %+v", m)
	}

	// A second turn in the chat continues the same context in a new task.
	run, err = tr.Send(ctx, Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "again", Token: "tok-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if m := k.callsOf("SendStreamingMessage")[1].message(t); m.ContextID != "ctx-1" {
		t.Fatalf("second turn context = %q", m.ContextID)
	}
	if d.task(t, owner, thread, "task-2").State != "COMPLETED" {
		t.Fatal("second task not completed")
	}
	var states []a2a.TaskState
	for _, info := range obs.all() {
		if info.TaskID == "task-1" {
			states = append(states, info.State)
		}
	}
	if len(states) < 2 || states[len(states)-1] != a2a.TaskStateCompleted {
		t.Fatalf("observer states = %v", states)
	}
}

func TestRunKeepsConsumingAfterTheClientDisconnects(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	gate := make(chan struct{})
	k.onStream("SendStreamingMessage", func(ctx context.Context, _ *rpcCall, emit func(a2a.Event)) {
		events := retarget(loadEvents(t, "s1-hello.sse"), "task-d", "ctx-d")
		emit(events[0])
		select {
		case <-gate:
		case <-ctx.Done():
			return
		}
		for _, ev := range events[1:] {
			emit(ev)
		}
	})
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), nil)

	reqCtx, cancel := context.WithCancel(context.Background())
	run, err := tr.Send(reqCtx, Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	cancel() // the browser went away
	close(gate)
	if err = run.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	equal(t, d.eventKinds(t, thread), helloKinds())
}

func TestApprovalPauseAndDecision(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(_ context.Context, c *rpcCall, emit func(a2a.Event)) {
		if m := c.message(t); m.TaskID == "" {
			replay(t, "s3-pause.sse", "task-a", "ctx-a", emit)
			return
		}
		replay(t, "s3-resume.sse", "task-a", "ctx-a", emit)
	})
	owner, other := d.user(t, "alice"), d.user(t, "mallory")
	thread := d.thread(t, owner, "utils-agent")
	ref := AgentRef{Namespace: "ai-agents", Name: "utils"}
	tr := newTracker(t, d, k.gateway(t), nil)
	obs := &recorder{}
	tr.AddObserver(obs)
	ctx := context.Background()

	run, err := tr.Send(ctx, Turn{Owner: owner, Thread: thread, Agent: ref, AgentName: "utils-agent", Text: "Calculate 12*12", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if d.task(t, owner, thread, "task-a").State != "INPUT_REQUIRED" {
		t.Fatal("task should be waiting for the owner")
	}
	var pause *Pause
	for _, info := range obs.all() {
		if info.Pause != nil {
			pause = info.Pause
		}
	}
	if pause == nil || len(pause.Tools) != 1 || pause.Tools[0].GetName() != "utils_calculate" {
		t.Fatalf("observer pause = %+v", pause)
	}
	toolID := pause.Tools[0].GetId()

	// Only the owner can decide, and only on tasks of their own chats.
	if _, err = tr.RespondToolApproval(ctx, other, thread, "task-a", "tok", []ToolDecision{{ID: toolID, Approved: true}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other owner: %v", err)
	}
	run, err = tr.RespondToolApproval(ctx, owner, thread, "task-a", "tok", []ToolDecision{{ID: toolID, Approved: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	equal(t, d.eventKinds(t, thread), []string{
		"SUBMITTED", "WORKING", "call:utils-agent/utils_calculate", "INPUT_REQUIRED", "approval:APPROVAL_KIND_TOOL_APPROVAL:utils-agent",
		"WORKING", "done:utils_calculate", "started:utils-agent", "delta:144", "delta:144!", "completed:144", "COMPLETED",
	})
	if d.task(t, owner, thread, "task-a").State != "COMPLETED" {
		t.Fatal("task should be completed")
	}

	// The response resumes the same task and context, with the extension in both places (S3).
	resume := k.callsOf("SendStreamingMessage")[1]
	requireHeaders(t, resume, "tok")
	m := resume.message(t)
	meta, _ := m.Metadata[HITLExtension].(map[string]any)
	approvals, _ := meta["approvals"].([]any)
	first, _ := approvals[0].(map[string]any)
	if m.TaskID != "task-a" || m.ContextID != "ctx-a" || len(m.Extensions) != 1 || meta["type"] != "tool_approval_response" ||
		first["id"] != toolID || first["approved"] != true {
		t.Fatalf("resume message = %+v", m)
	}

	// A decision that arrives after the task finished is "already decided", without bothering Kagent.
	before := len(k.callsOf("SendStreamingMessage"))
	if _, err = tr.RespondToolApproval(ctx, owner, thread, "task-a", "tok", []ToolDecision{{ID: toolID}}); !errors.Is(err, ErrAlreadyDecided) {
		t.Fatalf("late decision: %v", err)
	}
	if len(k.callsOf("SendStreamingMessage")) != before {
		t.Fatal("a finished task must not be contacted")
	}
}

func TestResponseBuilders(t *testing.T) {
	ref := TaskRef{TaskID: "t", ContextID: "c"}
	p, err := ToolApprovalResponse(ref, []ToolDecision{{ID: "adk-1", Approved: true}, {ID: "adk-2", Reason: "no"}})
	if err != nil {
		t.Fatal(err)
	}
	meta := p.Metadata[HITLExtension].(map[string]any)
	got := fmt.Sprint(meta["approvals"])
	if meta["type"] != "tool_approval_response" || !strings.Contains(got, "id:adk-1") || !strings.Contains(got, "rejection_reason:no") || p.TaskID != "t" || p.ContextID != "c" || p.Text != "Rejected." {
		t.Fatalf("approval = %+v", p)
	}
	a, err := AskUserResponse(ref, "adk-9", [][]string{{"42"}, {"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	ameta := a.Metadata[HITLExtension].(map[string]any)
	if ameta["type"] != "ask_user_response" || ameta["id"] != "adk-9" || fmt.Sprint(ameta["answers"]) != "[map[answer:[42]] map[answer:[a b]]]" {
		t.Fatalf("ask_user = %+v", a)
	}
	if _, err = ToolApprovalResponse(TaskRef{}, []ToolDecision{{ID: "x"}}); err == nil {
		t.Fatal("task id is required")
	}
	if _, err = ToolApprovalResponse(ref, nil); err == nil {
		t.Fatal("a decision is required")
	}
}

func TestLongTaskFinishedByPushNotification(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	var done atomic.Bool
	task := func() *a2a.Task {
		t := &a2a.Task{ID: "task-p", ContextID: "ctx-p", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}
		if done.Load() {
			t.Status.State = a2a.TaskStateCompleted
			t.Artifacts = []*a2a.Artifact{{ID: "m1", Parts: a2a.ContentParts{a2a.NewTextPart("all done")}}}
		}
		return t
	}
	var pushURL atomic.Value
	k.on("SendMessage", func(c *rpcCall) (any, int) {
		if cfg := c.config(); cfg != nil && cfg.PushConfig != nil {
			pushURL.Store(cfg.PushConfig.URL)
		}
		return a2a.StreamResponse{Event: &a2a.Task{ID: "task-p", ContextID: "ctx-p", Status: a2a.TaskStatus{State: a2a.TaskStateSubmitted}}}, 0
	})
	k.on("GetTask", func(*rpcCall) (any, int) { return task(), 0 })
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), func(o *Options) {
		o.PushBaseURL = "https://harness.example.com/"
		o.Tokens = staticTokens{owner: "tok-bg"} // callbacks arrive without a request, so the stored session supplies the token
	})
	obs := &recorder{}
	tr.AddObserver(obs)
	ctx := context.Background()

	ref, err := tr.StartLong(ctx, Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "long job", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if ref.TaskID != "task-p" || ref.ContextID != "ctx-p" {
		t.Fatalf("ref = %+v", ref)
	}
	send := k.callsOf("SendMessage")[0]
	requireHeaders(t, send, "tok-bg")
	if cfg := send.config(); cfg == nil || !cfg.ReturnImmediately {
		t.Fatalf("config = %+v", cfg)
	}
	url, _ := pushURL.Load().(string)
	token, ok := strings.CutPrefix(url, "https://harness.example.com/api/a2a/push/")
	if !ok || len(token) < 32 {
		t.Fatalf("push url = %q", url)
	}
	row := d.task(t, owner, thread, "task-p")
	if !bytes.Equal(row.PushTokenHash, hashToken(token)) || bytes.Contains(row.PushTokenHash, []byte(token)) || row.State != "SUBMITTED" {
		t.Fatalf("row = %+v", row)
	}
	if len(k.callsOf("SubscribeToTask")) != 0 {
		t.Fatal("a push-tracked task must not hold a stream open")
	}

	// The public webhook: the secret in the path is the only credential.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/a2a/push/{token}", (&Module{tracker: tr}).push)
	call := func(path string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"statusUpdate":{"taskId":"task-p"}}`)))
		return rec.Code
	}
	if code := call("/api/a2a/push/" + strings.Repeat("x", 43)); code != http.StatusNotFound {
		t.Fatalf("unknown token = %d", code)
	}
	if code := call("/api/a2a/push/short"); code != http.StatusNotFound {
		t.Fatalf("short token = %d", code)
	}

	done.Store(true)
	if code := call("/api/a2a/push/" + token); code != http.StatusNoContent {
		t.Fatalf("callback = %d", code)
	}
	eventually(t, "task completed by callback", func() bool { return d.task(t, owner, thread, "task-p").State == "COMPLETED" })
	want := []string{"SUBMITTED", "started:cluster-doctor", "delta:all done", "completed:all done", "COMPLETED"}
	equal(t, d.eventKinds(t, thread), want)

	// Callbacks repeat; the task read is the truth, so a duplicate adds nothing.
	if code := call("/api/a2a/push/" + token); code != http.StatusNoContent {
		t.Fatalf("duplicate callback = %d", code)
	}
	time.Sleep(200 * time.Millisecond)
	tr.wg.Wait()
	equal(t, d.eventKinds(t, thread), want)
	if last := obs.all(); last[len(last)-1].State != a2a.TaskStateCompleted {
		t.Fatalf("observer = %+v", last)
	}

	bare := newTracker(t, d, k.gateway(t), nil)
	if _, err = bare.StartLong(ctx, Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "x"}); !errors.Is(err, ErrPushDisabled) {
		t.Fatalf("without a push base URL: %v", err)
	}
}

// hanging is a stream that reports a task started and part of its answer, then stalls until the client leaves.
// The task keeps progressing inside the agent: GetTask and SubscribeToTask serve what a real Kagent would.
func hangingKagent(t *testing.T, k *kagentStub) {
	partial := func(text string, state a2a.TaskState) *a2a.Task {
		return &a2a.Task{ID: "task-r", ContextID: "ctx-r", Status: a2a.TaskStatus{State: state},
			Artifacts: []*a2a.Artifact{{ID: "m1", Parts: a2a.ContentParts{a2a.NewTextPart(text)}}}}
	}
	k.onStream("SendStreamingMessage", func(ctx context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-r", ContextID: "ctx-r", Status: a2a.TaskStatus{State: a2a.TaskStateSubmitted}})
		emit(&a2a.TaskStatusUpdateEvent{TaskID: "task-r", ContextID: "ctx-r", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		emit(&a2a.TaskArtifactUpdateEvent{TaskID: "task-r", ContextID: "ctx-r", Artifact: &a2a.Artifact{ID: "m1", Parts: a2a.ContentParts{a2a.NewTextPart("Hello, ")}}})
		<-ctx.Done()
	})
	k.on("GetTask", func(*rpcCall) (any, int) { return partial("Hello, wor", a2a.TaskStateWorking), 0 })
	k.onStream("SubscribeToTask", func(_ context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(partial("Hello, wor", a2a.TaskStateWorking))
		emit(&a2a.TaskArtifactUpdateEvent{TaskID: "task-r", ContextID: "ctx-r", Append: true, Artifact: &a2a.Artifact{ID: "m1", Parts: a2a.ContentParts{a2a.NewTextPart("ld")}}})
		emit(&a2a.TaskArtifactUpdateEvent{TaskID: "task-r", ContextID: "ctx-r", LastChunk: true, Artifact: &a2a.Artifact{ID: "m1", Parts: a2a.ContentParts{a2a.NewTextPart("Hello, world")}}})
		emit(partial("Hello, world", a2a.TaskStateCompleted))
	})
}

// startInterrupted starts a turn whose stream stalls, then stops the tracker, as a backend restart would.
func startInterrupted(t *testing.T, d *testDB, k *kagentStub, owner, thread uuid.UUID) {
	t.Helper()
	tr := newTracker(t, d, k.gateway(t), func(o *Options) { o.Lease = 600 * time.Millisecond })
	if _, err := tr.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "write", Token: "tok-old"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "partial text stored", func() bool { return strings.Contains(strings.Join(d.eventKinds(t, thread), "|"), "delta:Hello, ") })
	tr.Close()
	if row := d.task(t, owner, thread, "task-r"); row.State != "WORKING" {
		t.Fatalf("interrupted task state = %s", row.State)
	}
}

func TestReconnectAfterBackendRestart(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	hangingKagent(t, k)
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	startInterrupted(t, d, k, owner, thread)

	tr := newTracker(t, d, k.gateway(t), func(o *Options) {
		o.Lease = 600 * time.Millisecond
		o.Tokens = staticTokens{owner: "tok-fresh"}
	})
	// The previous process was just alive, so its lease still holds and nothing is taken over yet.
	if err := tr.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if len(k.callsOf("SubscribeToTask")) != 0 {
		t.Fatal("resumed a task whose lease had not expired")
	}

	time.Sleep(700 * time.Millisecond)
	if err := tr.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "task completed after restart", func() bool { return d.task(t, owner, thread, "task-r").State == "COMPLETED" })

	// Stored events end up complete and ordered: nothing lost, nothing duplicated, the snapshot filled the gap.
	equal(t, d.eventKinds(t, thread), []string{
		"SUBMITTED", "WORKING", "started:cluster-doctor", "delta:Hello, ",
		"delta:Hello, wor", "delta:ld+", "delta:Hello, world!", "completed:Hello, world", "COMPLETED",
	})
	if len(k.callsOf("GetTask")) == 0 || len(k.callsOf("SubscribeToTask")) == 0 {
		t.Fatal("resume must use GetTask and SubscribeToTask")
	}
	for _, c := range append(k.callsOf("GetTask"), k.callsOf("SubscribeToTask")...) {
		requireHeaders(t, c, "tok-fresh") // background calls use the user's current token, not the stale request token
	}
	msgs, err := d.q.ListThreadMessages(context.Background(), pg(thread))
	if err != nil || len(msgs) != 1 || !strings.Contains(string(msgs[0].ContentParts), "Hello, world") {
		t.Fatalf("messages = %+v err %v", msgs, err)
	}
}

func TestResumeWithoutATokenAsksTheUserInsteadOfFailing(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	hangingKagent(t, k)
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	startInterrupted(t, d, k, owner, thread)
	time.Sleep(700 * time.Millisecond)

	signedOut := newTracker(t, d, k.gateway(t), func(o *Options) { o.Lease = 600 * time.Millisecond; o.ReconcileInterval = 100 * time.Millisecond })
	if err := signedOut.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "task flagged", func() bool { return d.task(t, owner, thread, "task-r").NeedsUserAction })
	if row := d.task(t, owner, thread, "task-r"); row.State != "WORKING" {
		t.Fatalf("a signed-out user's task must stay open, got %s", row.State)
	}
	time.Sleep(150 * time.Millisecond)
	if err := signedOut.Resume(context.Background()); err != nil { // retried; the notice is stored once
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	notices := 0
	for _, k := range d.eventKinds(t, thread) {
		if k == "error:CHAT_ERROR_CODE_OTHER" {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("sign-in notices = %d in %q", notices, d.eventKinds(t, thread))
	}

	signedIn := newTracker(t, d, k.gateway(t), func(o *Options) {
		o.Lease, o.ReconcileInterval = 600*time.Millisecond, 100*time.Millisecond
		o.Tokens = staticTokens{owner: "tok-fresh"}
	})
	time.Sleep(200 * time.Millisecond)
	if err := signedIn.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "task completed once the user is back", func() bool { return d.task(t, owner, thread, "task-r").State == "COMPLETED" })
	if d.task(t, owner, thread, "task-r").NeedsUserAction {
		t.Fatal("flag should clear")
	}
}

func TestOwnershipIsEnforced(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(_ context.Context, _ *rpcCall, emit func(a2a.Event)) {
		replay(t, "s1-hello.sse", "task-victim", "ctx-victim", emit)
	})
	alice, mallory := d.user(t, "alice"), d.user(t, "mallory")
	aliceThread := d.thread(t, alice, "cluster-doctor")
	malloryThread := d.thread(t, mallory, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), nil)
	ctx := context.Background()
	turn := func(o, th uuid.UUID) Turn {
		return Turn{Owner: o, Thread: th, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"}
	}

	run, err := tr.Send(ctx, turn(alice, aliceThread))
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	before := d.eventKinds(t, aliceThread)

	if _, err = tr.Send(ctx, turn(mallory, aliceThread)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("someone else's chat: %v", err)
	}
	bad := turn(alice, aliceThread)
	bad.AgentName = "other-agent"
	if _, err = tr.Send(ctx, bad); !errors.Is(err, ErrWrongTarget) {
		t.Fatalf("wrong agent: %v", err)
	}
	// Kagent has no isolation: if it hands mallory alice's task id, the tracker must refuse it.
	if _, err = tr.Send(ctx, turn(mallory, malloryThread)); !errors.Is(err, ErrForeignTask) {
		t.Fatalf("foreign task id: %v", err)
	}
	if got := d.eventKinds(t, malloryThread); len(got) != 0 {
		t.Fatalf("a foreign task leaked events into another chat: %q", got)
	}
	equal(t, d.eventKinds(t, aliceThread), before)
	if _, err = tr.RespondToolApproval(ctx, mallory, aliceThread, "task-victim", "tok", []ToolDecision{{ID: "x"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("decision on someone else's task: %v", err)
	}
	if err = tr.Cancel(ctx, mallory, aliceThread, "tok"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancel of someone else's chat: %v", err)
	}
}

func TestRefusedTurnsAreStoredAsChatErrors(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.rejectBody = `{"error":{"code":"budget_reached"}}`
	k.reject = func(*rpcCall) int { return http.StatusTooManyRequests }
	k.onStream("SendStreamingMessage", func(context.Context, *rpcCall, func(a2a.Event)) {})
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), nil)

	_, err := tr.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"})
	var status *StatusError
	if !errors.As(err, &status) || status.Status != 429 {
		t.Fatalf("err = %v", err)
	}
	equal(t, d.eventKinds(t, thread), []string{"error:CHAT_ERROR_CODE_BUDGET_REACHED"})

	if _, err = tr.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi"}); !errors.Is(err, ErrNoToken) {
		t.Fatalf("without any token: %v", err)
	}
}

func TestRunPastTheMaximumDurationIsCancelled(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(ctx context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-m", ContextID: "ctx-m", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		<-ctx.Done()
	})
	k.on("GetTask", func(*rpcCall) (any, int) {
		return &a2a.Task{ID: "task-m", ContextID: "ctx-m", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, 0
	})
	k.onStream("SubscribeToTask", func(ctx context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-m", ContextID: "ctx-m", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		<-ctx.Done()
	})
	k.on("CancelTask", func(*rpcCall) (any, int) {
		return &a2a.Task{ID: "task-m", ContextID: "ctx-m", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}, 0
	})
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), func(o *Options) { o.MaxRunDuration = 400 * time.Millisecond })

	run, err := tr.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run error = %v", err)
	}
	equal(t, d.eventKinds(t, thread), []string{"WORKING", "CANCELED", "error:CHAT_ERROR_CODE_OTHER"})
	if d.task(t, owner, thread, "task-m").State != "CANCELED" || len(k.callsOf("CancelTask")) != 1 {
		t.Fatal("the task should have been cancelled at the agent")
	}
}

func TestCancelTurn(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(ctx context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-c", ContextID: "ctx-c", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		<-ctx.Done()
	})
	k.on("CancelTask", func(c *rpcCall) (any, int) {
		if c.taskID() != "task-c" {
			t.Errorf("cancelled %q", c.taskID())
		}
		return &a2a.Task{ID: "task-c", ContextID: "ctx-c", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}, 0
	})
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), nil)
	ctx := context.Background()
	if _, err := tr.Send(ctx, Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	// Nothing is left to cancel in an idle chat.
	idle := d.thread(t, owner, "cluster-doctor")
	if err := tr.Cancel(ctx, owner, idle, "tok"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("idle chat: %v", err)
	}
	if err := tr.Cancel(ctx, owner, thread, "tok"); err != nil {
		t.Fatal(err)
	}
	if d.task(t, owner, thread, "task-c").State != "WORKING" && len(k.callsOf("CancelTask")) != 1 {
		t.Fatal("cancel not sent")
	}
	if _, err := tr.Send(ctx, Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "again", Token: "tok"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second turn while one runs: %v", err)
	}
}

// The agent can complete a cancellation seconds after the harness's 10s cancel window
// (waking and checkpointing a sandboxed session), so the cancel call errors while the
// task is already terminal at the agent. Expiry must reconcile with the actual state:
// an open row with nobody following it locks the chat for sending and deleting.
func TestExpireReconcilesWhenTheCancelLandsLate(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(ctx context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-l", ContextID: "ctx-l", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		<-ctx.Done()
	})
	k.onError("CancelTask", -32002, "task cannot be canceled")
	k.on("GetTask", func(*rpcCall) (any, int) {
		return &a2a.Task{ID: "task-l", ContextID: "ctx-l", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}, 0
	})
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), func(o *Options) { o.MaxRunDuration = 400 * time.Millisecond })
	run, err := tr.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run error = %v", err)
	}
	equal(t, d.eventKinds(t, thread), []string{"WORKING", "CANCELED", "error:CHAT_ERROR_CODE_OTHER"})
	if row := d.task(t, owner, thread, "task-l"); row.State != "CANCELED" {
		t.Fatalf("task state = %s, want CANCELED (the chat must unblock)", row.State)
	}
}

// When the agent no longer knows the task at all, expiry still has to close the row.
func TestExpireClosesTheRowWhenTheTaskIsGone(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(ctx context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-g", ContextID: "ctx-g", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		<-ctx.Done()
	})
	k.onError("CancelTask", -32001, "task not found")
	k.onError("GetTask", -32001, "task not found")
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), func(o *Options) { o.MaxRunDuration = 400 * time.Millisecond })
	run, err := tr.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run error = %v", err)
	}
	if row := d.task(t, owner, thread, "task-g"); row.State != "CANCELED" {
		t.Fatalf("task state = %s, want CANCELED (the chat must unblock)", row.State)
	}
}

// Stop must reconcile an orphaned row whose task the agent already cancelled, instead
// of returning the agent's refusal forever while the chat stays locked.
func TestCancelTurnReconcilesAnAlreadyCanceledTask(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(ctx context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-x", ContextID: "ctx-x", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		<-ctx.Done()
	})
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr1 := newTracker(t, d, k.gateway(t), nil)
	if _, err := tr1.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "task stored", func() bool { return d.task(t, owner, thread, "task-x").State == "WORKING" })
	tr1.Close() // the backend restarts; nobody follows the task now
	k.onError("CancelTask", -32002, "task cannot be canceled")
	k.on("GetTask", func(*rpcCall) (any, int) {
		return &a2a.Task{ID: "task-x", ContextID: "ctx-x", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}, 0
	})
	tr2 := newTracker(t, d, k.gateway(t), nil)
	if err := tr2.Cancel(context.Background(), owner, thread, "tok"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if row := d.task(t, owner, thread, "task-x"); row.State != "CANCELED" {
		t.Fatalf("task state = %s, want CANCELED (the chat must unblock)", row.State)
	}
}

// A cancel that fails while the task is genuinely still running must still surface
// the error: reconciling is not a licence to report success for a live turn.
func TestCancelTurnStillReportsRealFailures(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(ctx context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-f", ContextID: "ctx-f", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		<-ctx.Done()
	})
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr1 := newTracker(t, d, k.gateway(t), nil)
	if _, err := tr1.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "task stored", func() bool { return d.task(t, owner, thread, "task-f").State == "WORKING" })
	tr1.Close()
	k.on("CancelTask", func(*rpcCall) (any, int) { return nil, http.StatusInternalServerError })
	k.on("GetTask", func(*rpcCall) (any, int) {
		return &a2a.Task{ID: "task-f", ContextID: "ctx-f", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, 0
	})
	tr2 := newTracker(t, d, k.gateway(t), nil)
	if err := tr2.Cancel(context.Background(), owner, thread, "tok"); err == nil {
		t.Fatal("cancel of a live task whose cancel failed must report the error")
	}
	if row := d.task(t, owner, thread, "task-f"); row.State != "WORKING" {
		t.Fatalf("task state = %s, want WORKING", row.State)
	}
}

// Following a task the agent no longer knows must close the row, not leave it open
// for the sweeper to retry forever.
func TestFollowClosesTheRowWhenTheTaskVanishes(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(_ context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-v", ContextID: "ctx-v", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		// the stream ends without a terminal state
	})
	k.onError("GetTask", -32001, "task not found")
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	tr := newTracker(t, d, k.gateway(t), nil)
	run, err := tr.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(context.Background()); err == nil {
		t.Fatal("following a vanished task must end the run")
	}
	if row := d.task(t, owner, thread, "task-v"); row.State != "FAILED" {
		t.Fatalf("task state = %s, want FAILED (the chat must unblock)", row.State)
	}
}

func TestChatErrorsReachTheHookWithTheRunOwner(t *testing.T) {
	d, k := newTestDB(t), newKagentStub(t)
	k.onStream("SendStreamingMessage", func(_ context.Context, _ *rpcCall, emit func(a2a.Event)) {
		emit(&a2a.Task{ID: "task-e", ContextID: "ctx-e", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		emit(&a2a.TaskStatusUpdateEvent{TaskID: "task-e", ContextID: "ctx-e", Status: a2a.TaskStatus{State: a2a.TaskStateCompleted},
			Metadata: map[string]any{ErrorsMetadataKey: []any{map[string]any{"code": "upstream_unauthorized", "message": "gh: rejected", "server": "gh"}}}})
	})
	owner := d.user(t, "alice")
	thread := d.thread(t, owner, "cluster-doctor")
	type seen struct {
		owner uuid.UUID
		err   *harnessv1.ChatError
	}
	var mu sync.Mutex
	var got []seen
	tr := newTracker(t, d, k.gateway(t), func(o *Options) {
		o.OnChatError = func(_ context.Context, owner uuid.UUID, e *harnessv1.ChatError) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, seen{owner, e})
		}
	})
	run, err := tr.Send(context.Background(), Turn{Owner: owner, Thread: thread, Agent: doctor, AgentName: "cluster-doctor", Text: "hi", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0].owner != owner || got[0].err.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_UPSTREAM_UNAUTHORIZED || got[0].err.GetAppId() != "gh" {
		t.Fatalf("hook saw %+v", got)
	}
}

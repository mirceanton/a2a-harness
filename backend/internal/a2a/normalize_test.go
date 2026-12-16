package a2a

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

func TestFileOnlyMessages(t *testing.T) {
	n := NewNormalizer("agent", "")
	u := n.Normalize(&a2a.Message{ID: "inline", Parts: a2a.ContentParts{a2a.NewRawPart([]byte("secret"))}})
	if len(u.files) != 1 || string(u.files[0].data) != "secret" || len(u.Events) != 2 || u.Events[1].GetMessageCompleted().GetMessage() != u.files[0].message {
		t.Fatal("file-only message did not reach completion")
	}
	tr := &Tracker{}
	tr.saveFiles(t.Context(), &runState{}, u.files)
	if !strings.Contains(partsText(u.files[0].message.GetParts()), "could not be saved") {
		t.Fatal("missing storage failure notice")
	}
	remote := n.Normalize(&a2a.Message{ID: "remote", Parts: a2a.ContentParts{a2a.NewFileURLPart("https://example.org/secret", "text/plain")}})
	if len(remote.files) != 0 || len(remote.Events) != 3 || strings.Contains(remote.Events[2].String(), "secret") {
		t.Fatal("unexpected remote file handling")
	}
}

// loadEvents reads a captured Kagent stream (.sse, one JSON-RPC response per data line) or a captured
// single JSON-RPC response carrying a task (.json) from testdata.
func loadEvents(t *testing.T, name string) []a2a.Event {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var payloads [][]byte
	if strings.HasSuffix(name, ".sse") {
		for _, line := range strings.Split(string(b), "\n") {
			if rest, ok := strings.CutPrefix(line, "data:"); ok {
				payloads = append(payloads, []byte(strings.TrimSpace(rest)))
			}
		}
	} else {
		payloads = [][]byte{b}
	}
	var events []a2a.Event
	for _, p := range payloads {
		var resp struct {
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(p, &resp); err != nil {
			t.Fatal(err)
		}
		var sr a2a.StreamResponse
		if err := json.Unmarshal(resp.Result, &sr); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		events = append(events, sr.Event)
	}
	return events
}

func normalizeAll(n *Normalizer, events []a2a.Event) (all []*harnessv1.ChatEvent, pauses []*Pause) {
	for _, ev := range events {
		u := n.Normalize(ev)
		all = append(all, u.Events...)
		if u.Pause != nil {
			pauses = append(pauses, u.Pause)
		}
	}
	return all, pauses
}

func newTestNormalizer(agent string) *Normalizer {
	n := NewNormalizer(agent, "")
	n.Now = func() time.Time { return time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC) }
	return n
}

// kinds renders a compact signature of an event list for assertions.
func kinds(events []*harnessv1.ChatEvent) []string {
	var out []string
	for _, e := range events {
		switch v := e.GetEvent().(type) {
		case *harnessv1.ChatEvent_MessageStarted:
			out = append(out, "started:"+v.MessageStarted.GetMessage().GetAgentName())
		case *harnessv1.ChatEvent_MessageDelta:
			s := "delta:" + v.MessageDelta.GetText()
			if v.MessageDelta.GetAppend() {
				s += "+"
			}
			if v.MessageDelta.GetLastChunk() {
				s += "!"
			}
			out = append(out, s)
		case *harnessv1.ChatEvent_MessageCompleted:
			out = append(out, "completed:"+partsText(v.MessageCompleted.GetMessage().GetParts()))
		case *harnessv1.ChatEvent_SubAgentFinding:
			out = append(out, "finding:"+v.SubAgentFinding.GetAgentName()+":"+partsText(v.SubAgentFinding.GetParts()))
		case *harnessv1.ChatEvent_ToolCallStarted:
			out = append(out, "call:"+v.ToolCallStarted.GetAgentName()+"/"+v.ToolCallStarted.GetToolName())
		case *harnessv1.ChatEvent_ToolCallFinished:
			s := "done:" + v.ToolCallFinished.GetToolName()
			if v.ToolCallFinished.GetError() != "" {
				s += "!err"
			}
			out = append(out, s)
		case *harnessv1.ChatEvent_ApprovalRequested:
			out = append(out, "approval:"+v.ApprovalRequested.GetKind().String()+":"+v.ApprovalRequested.GetAgentName())
		case *harnessv1.ChatEvent_TaskStateChange:
			out = append(out, strings.TrimPrefix(v.TaskStateChange.GetState().String(), "TASK_STATE_"))
		case *harnessv1.ChatEvent_Error:
			out = append(out, "error:"+v.Error.GetCode().String())
		default:
			out = append(out, "?")
		}
	}
	return out
}

func equal(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events differ\n got: %q\nwant: %q", got, want)
	}
}

func TestHelloStream(t *testing.T) {
	n := newTestNormalizer("cluster-doctor")
	events, pauses := normalizeAll(n, loadEvents(t, "s1-hello.sse"))
	equal(t, kinds(events), []string{
		"SUBMITTED", "WORKING",
		"started:cluster-doctor", "delta:ok", "delta:ok!", "completed:ok", "COMPLETED",
	})
	if len(pauses) != 0 {
		t.Fatalf("unexpected pause %v", pauses)
	}
	// The completed message is keyed by the A2A artifact id, so deltas and the final message correlate.
	var delta, done string
	for _, e := range events {
		if d := e.GetMessageDelta(); d != nil {
			delta = d.GetMessageId()
		}
		if c := e.GetMessageCompleted(); c != nil {
			done = c.GetMessage().GetId()
			if c.GetMessage().GetAuthor() != harnessv1.MessageAuthor_MESSAGE_AUTHOR_AGENT || c.GetMessage().GetTaskId() == "" {
				t.Fatalf("message metadata: %v", c.GetMessage())
			}
		}
	}
	if delta == "" || delta != done {
		t.Fatalf("message ids differ: delta %q completed %q", delta, done)
	}
}

func TestToolApprovalPauseAndResume(t *testing.T) {
	n := newTestNormalizer("utils-agent")
	events, pauses := normalizeAll(n, loadEvents(t, "s3-pause.sse"))
	// The "requires confirmation" function_response must not finish the call: it is parked until decided.
	equal(t, kinds(events), []string{
		"SUBMITTED", "WORKING", "call:utils-agent/utils_calculate", "INPUT_REQUIRED", "approval:APPROVAL_KIND_TOOL_APPROVAL:utils-agent",
	})
	if len(pauses) != 1 {
		t.Fatalf("pauses = %d", len(pauses))
	}
	p := pauses[0]
	if p.Kind != harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL || len(p.Tools) != 1 {
		t.Fatalf("pause = %+v", p)
	}
	tool := p.Tools[0]
	if tool.GetName() != "utils_calculate" || !strings.HasPrefix(tool.GetId(), "adk-") || !strings.HasPrefix(tool.GetCallId(), "call_") ||
		tool.GetArgs().AsMap()["expression"] != "12*12" {
		t.Fatalf("tool = %v", tool)
	}
	if !strings.Contains(p.Hint, "approve or reject") {
		t.Fatalf("hint = %q", p.Hint)
	}
	var approval *harnessv1.Approval
	for _, e := range events {
		if a := e.GetApprovalRequested(); a != nil {
			approval = a
		}
	}
	if approval.GetTitle() != "utils_calculate" || approval.GetState() != harnessv1.ApprovalState_APPROVAL_STATE_PENDING || approval.GetTaskId() == "" {
		t.Fatalf("approval = %v", approval)
	}

	// Resuming continues with the same normalizer: the call finishes with its real result, then the answer.
	resumed, _ := normalizeAll(n, loadEvents(t, "s3-resume.sse"))
	equal(t, kinds(resumed), []string{
		"WORKING", "done:utils_calculate", "started:utils-agent", "delta:144", "delta:144!", "completed:144", "COMPLETED",
	})
}

func TestRejectedToolCallFinishesWithError(t *testing.T) {
	n := newTestNormalizer("utils-agent")
	events, _ := normalizeAll(n, loadEvents(t, "s3-rejected.json"))
	got := kinds(events)
	found := false
	for _, k := range got {
		if k == "done:utils_calculate!err" {
			found = true
		}
	}
	if !found || got[len(got)-1] != "COMPLETED" {
		t.Fatalf("events = %q", got)
	}
}

func TestAskUserPause(t *testing.T) {
	n := newTestNormalizer("ask-agent")
	events, pauses := normalizeAll(n, loadEvents(t, "s3-ask-user.json"))
	if len(pauses) != 1 {
		t.Fatalf("pauses = %d", len(pauses))
	}
	p := pauses[0]
	if p.Kind != harnessv1.ApprovalKind_APPROVAL_KIND_ASK_USER || !strings.HasPrefix(p.RequestID, "adk-") ||
		len(p.Questions) != 1 || p.Questions[0].GetQuestion() != "What is your favourite number?" || p.Questions[0].GetMultiple() {
		t.Fatalf("pause = %+v", p)
	}
	last := events[len(events)-1].GetApprovalRequested()
	if last == nil || last.GetTitle() != "What is your favourite number?" || last.GetRequestId() != p.RequestID {
		t.Fatalf("approval event = %v", last)
	}
	// ask_user is a built-in; its pending "call" is surfaced as a tool call that stays open.
	for _, k := range kinds(events) {
		if k == "done:ask_user" {
			t.Fatalf("ask_user call finished while pending: %q", kinds(events))
		}
	}
}

func TestTeamPauseNamesTheMemberAndKeepsFindings(t *testing.T) {
	n := newTestNormalizer("lead")
	events, pauses := normalizeAll(n, loadEvents(t, "s2-team-pause.json"))
	if len(pauses) != 1 || pauses[0].Agent != "calculator" {
		t.Fatalf("pauses = %+v", pauses)
	}
	got := kinds(events)
	want := []string{"call:calculator/utils_calculate", "INPUT_REQUIRED", "approval:APPROVAL_KIND_TOOL_APPROVAL:calculator"}
	equal(t, got, want)

	n = newTestNormalizer("lead")
	events, _ = normalizeAll(n, loadEvents(t, "s2-team-approved.json"))
	equal(t, kinds(events), []string{
		"call:calculator/utils_calculate", "done:utils_calculate", "started:calculator", "delta:17*23 = 391", "completed:17*23 = 391",
		"finding:calculator:17*23 = 391", "COMPLETED",
	})
}

func TestInvokeAgentYieldsSubAgentFinding(t *testing.T) {
	n := newTestNormalizer("spike-s4-team")
	events, _ := normalizeAll(n, loadEvents(t, "s4-invoke-agent.json"))
	got := kinds(events)
	for _, want := range []string{"call:spike-s4-team/invoke_agent", "done:invoke_agent", "finding:spike-s4-hello:Hello from spike-s4-hello."} {
		ok := false
		for _, k := range got {
			ok = ok || k == want
		}
		if !ok {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
}

// A snapshot after a restart must only add what is missing, judged against the events already stored.
func TestSnapshotIsReconciledAgainstStoredEvents(t *testing.T) {
	first := newTestNormalizer("utils-agent")
	stored, _ := normalizeAll(first, loadEvents(t, "s3-pause.sse")[:5]) // stream cut after the artifacts, before the pause

	snapshot := loadEvents(t, "s3-pause.sse")[5] // the final INPUT_REQUIRED task snapshot
	second := newTestNormalizer("utils-agent")
	second.taskID = string(snapshot.TaskInfo().TaskID)
	for _, e := range stored {
		second.Seed(e)
	}
	u := second.Normalize(snapshot)
	equal(t, kinds(u.Events), []string{"INPUT_REQUIRED", "approval:APPROVAL_KIND_TOOL_APPROVAL:utils-agent"})

	// Once the approval is stored too, the same snapshot is a no-op but still reports the pause.
	third := newTestNormalizer("utils-agent")
	third.taskID = second.taskID
	for _, e := range append(stored, u.Events...) {
		third.Seed(e)
	}
	again := third.Normalize(snapshot)
	if len(again.Events) != 0 || again.Pause == nil || again.State != a2a.TaskStateInputRequired {
		t.Fatalf("replayed snapshot produced %q pause=%v", kinds(again.Events), again.Pause)
	}
}

func TestFinalSnapshotAfterStreamAddsNothing(t *testing.T) {
	events := loadEvents(t, "s1-hello.sse")
	n := newTestNormalizer("a")
	all, _ := normalizeAll(n, events)
	// Feed the final snapshot again: no event.
	u := n.Normalize(events[len(events)-1])
	if len(u.Events) != 0 {
		t.Fatalf("duplicate snapshot produced %q (stream was %q)", kinds(u.Events), kinds(all))
	}
}

func TestPartialSnapshotThenLiveChunks(t *testing.T) {
	n := NewNormalizer("a", "t1")
	task := &a2a.Task{ID: "t1", ContextID: "c1", Status: a2a.TaskStatus{State: a2a.TaskStateWorking},
		Artifacts: []*a2a.Artifact{{ID: "m1", Parts: a2a.ContentParts{a2a.NewTextPart("Hello, ")}}}}
	u := n.Normalize(task)
	equal(t, kinds(u.Events), []string{"started:a", "delta:Hello, ", "WORKING"})
	u = n.Normalize(&a2a.TaskArtifactUpdateEvent{TaskID: "t1", ContextID: "c1", Append: true,
		Artifact: &a2a.Artifact{ID: "m1", Parts: a2a.ContentParts{a2a.NewTextPart("world")}}})
	equal(t, kinds(u.Events), []string{"delta:world+"})
	u = n.Normalize(&a2a.TaskArtifactUpdateEvent{TaskID: "t1", ContextID: "c1", LastChunk: true,
		Artifact: &a2a.Artifact{ID: "m1", Parts: a2a.ContentParts{a2a.NewTextPart("Hello, world")}}})
	equal(t, kinds(u.Events), []string{"delta:Hello, world!", "completed:Hello, world"})
}

func TestFailedTaskBecomesChatError(t *testing.T) {
	for _, tc := range []struct {
		text string
		code harnessv1.ChatErrorCode
		app  string
	}{
		{"agent run failed: OpenAI API error: 429 Too Many Requests", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED, ""},
		{`OpenAI API error: 429 {"error":"budget_reached","window":"day"}`, harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED, ""},
		{"agent run failed: OpenAI API error: 401 Unauthorized", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED, ""},
		{"jwt token expired at 12:01", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED, ""},
		{"the report rendered as a jwt-style claims table failed", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, ""},
		{"agent run failed: OpenAI API error: 403 Forbidden", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_ALLOWED, ""},
		{`tool failed: 403 {"error":"not_connected","server":"github","connect_url":"https://h/profile/connected-apps?connect=github"}`, harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED, "github"},
		{"model exploded", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, ""},
	} {
		n := NewNormalizer("a", "t1")
		u := n.Normalize(&a2a.TaskStatusUpdateEvent{TaskID: "t1", ContextID: "c1", Status: a2a.TaskStatus{
			State: a2a.TaskStateFailed, Message: a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart(tc.text))}})
		var ce *harnessv1.ChatError
		for _, e := range u.Events {
			if x := e.GetError(); x != nil {
				ce = x
			}
		}
		if ce == nil || ce.GetCode() != tc.code || ce.GetAppId() != tc.app || (tc.code == harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED && ce.GetServerId() == "" && strings.Contains(tc.text, `"server"`)) {
			t.Fatalf("%q -> %v", tc.text, ce)
		}
	}
}

func TestNotConnectedToolErrorIsSurfacedWhileTurnContinues(t *testing.T) {
	n := NewNormalizer("a", "t1")
	call := a2a.NewDataPart(map[string]any{"id": "c1", "name": "github_list_repos", "args": map[string]any{}})
	call.Metadata = map[string]any{metaPartType: partCall}
	resp := a2a.NewDataPart(map[string]any{"id": "c1", "name": "github_list_repos",
		"response": map[string]any{"error": `HTTP 403 {"error":"not_connected","server":"github"}`}})
	resp.Metadata = map[string]any{metaPartType: partResponse}
	u := n.Normalize(&a2a.TaskArtifactUpdateEvent{TaskID: "t1", Artifact: &a2a.Artifact{ID: "x", Parts: a2a.ContentParts{call}}})
	u2 := n.Normalize(&a2a.TaskArtifactUpdateEvent{TaskID: "t1", Artifact: &a2a.Artifact{ID: "y", Parts: a2a.ContentParts{resp}}})
	equal(t, kinds(append(u.Events, u2.Events...)), []string{"call:a/github_list_repos", "done:github_list_repos!err", "error:CHAT_ERROR_CODE_NOT_CONNECTED"})
	if got := u2.Events[len(u2.Events)-1].GetError().GetAppId(); got != "github" {
		t.Fatalf("app id = %q", got)
	}
}

func TestPauseWithoutPayloadIsAnError(t *testing.T) {
	n := NewNormalizer("a", "t1")
	u := n.Normalize(&a2a.TaskStatusUpdateEvent{TaskID: "t1", ContextID: "c1", Status: a2a.TaskStatus{
		State: a2a.TaskStateInputRequired, Message: a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("please approve"))}})
	equal(t, kinds(u.Events), []string{"INPUT_REQUIRED", "error:CHAT_ERROR_CODE_OTHER"})
	if u.Pause == nil || u.Pause.Kind != harnessv1.ApprovalKind_APPROVAL_KIND_UNSPECIFIED {
		t.Fatalf("pause = %+v", u.Pause)
	}
}

func TestChatErrorFromError(t *testing.T) {
	if e := ChatErrorFromError(&StatusError{Status: 429}); e.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED {
		t.Fatalf("a bare 429 is throttling, not a budget: %v", e)
	}
	if e := ChatErrorFromError(&StatusError{Status: 429, Body: `{"error":{"code":"budget_reached"}}`}); e.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED {
		t.Fatalf("429 with the limiter's body -> %v", e)
	}
	if e := ChatErrorFromError(&StatusError{Status: 429, Header: http.Header{"X-Ratelimit-Remaining": {"0"}}}); e.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED {
		t.Fatalf("empty 429 with the allowance spent -> %v", e)
	}
	if e := ChatErrorFromError(&StatusError{Status: 429, Header: http.Header{"X-Ratelimit-Remaining": {"900"}, "X-Ratelimit-Limit": {"1000"}}, Body: `{"error":"overloaded"}`}); e.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED {
		t.Fatalf("a provider 429 carrying the gateway's advisory headers -> %v", e)
	}
	if e := ChatErrorFromError(ErrNoToken); e.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED || e.GetMessage() == "" {
		t.Fatalf("no token -> %v", e)
	}
	if ChatErrorFromError(nil) != nil {
		t.Fatal("nil error must map to nil")
	}
}

func TestStateMappings(t *testing.T) {
	for _, s := range []a2a.TaskState{a2a.TaskStateSubmitted, a2a.TaskStateWorking, a2a.TaskStateInputRequired, a2a.TaskStateAuthRequired,
		a2a.TaskStateCompleted, a2a.TaskStateFailed, a2a.TaskStateCanceled, a2a.TaskStateRejected} {
		if ProtoState(s) == harnessv1.TaskState_TASK_STATE_UNSPECIFIED {
			t.Errorf("no proto state for %s", s)
		}
		if StateFromDB(DBState(s)) != s {
			t.Errorf("db round trip failed for %s", s)
		}
	}
}

package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

func TestSendParamsEncodesRawAndURLFileParts(t *testing.T) {
	const signedURL = "https://objects.example/file?X-Amz-Signature=test"
	req := SendParams{Files: []FileRef{
		{Name: "inline.txt", ContentType: "text/plain", Bytes: []byte("hello")},
		{Name: "big.pdf", ContentType: "application/pdf", URL: signedURL},
	}}.request()
	data, err := json.Marshal(req.Message)
	if err != nil {
		t.Fatal(err)
	}
	var msg a2a.Message
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatal(err)
	}
	if len(msg.Parts) != 2 || msg.Parts[0].Filename != "inline.txt" || msg.Parts[0].MediaType != "text/plain" ||
		string(msg.Parts[0].Raw()) != "hello" || msg.Parts[1].Filename != "big.pdf" ||
		msg.Parts[1].MediaType != "application/pdf" || msg.Parts[1].URL() != a2a.URL(signedURL) {
		t.Fatalf("unexpected wire message: %s", data)
	}
}

func TestNewGatewayValidatesTheURL(t *testing.T) {
	for _, bad := range []string{"", "a2a-gw.local", "ftp://x", "https://"} {
		if _, err := NewGateway(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	g, err := NewGateway("https://a2a-gw.home.mirceanton.com/")
	if err != nil {
		t.Fatal(err)
	}
	if got := g.EndpointURL(AgentRef{Namespace: "ai-agents", Name: "cluster-doctor"}); got != "https://a2a-gw.home.mirceanton.com/agents/ai-agents/cluster-doctor" {
		t.Fatalf("endpoint = %s", got)
	}
}

func TestFetchCardUsesTheGatewayPathAndMapsRefusals(t *testing.T) {
	var seen *http.Request
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// The card's own interface URL is cluster-internal; the client must never use it (S1).
		_, _ = fmt.Fprint(w, `{"name":"cluster_doctor","description":"d","supportedInterfaces":[{"url":"http://kagent-controller.ai-system.svc.cluster.local:8083/agents/ai-agents/cluster-doctor","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"capabilities":{"streaming":true},"defaultInputModes":["text"],"defaultOutputModes":["text"],"skills":[],"version":"v1"}`)
	}))
	defer srv.Close()
	g, _ := NewGateway(srv.URL)
	tok := func(context.Context) (string, error) { return "jwt", nil }

	card, err := g.FetchCard(context.Background(), AgentRef{Namespace: "ai-agents", Name: "cluster-doctor"}, tok)
	if err != nil || card.Name != "cluster_doctor" {
		t.Fatalf("card = %+v err %v", card, err)
	}
	if seen.URL.Path != "/agents/ai-agents/cluster-doctor/.well-known/agent-card.json" || seen.Header.Get("Authorization") != "Bearer jwt" ||
		seen.Header.Get("A2A-Version") != "1.0" {
		t.Fatalf("request = %s %v", seen.URL.Path, seen.Header)
	}
	status = http.StatusUnauthorized
	if _, err = g.FetchCard(context.Background(), AgentRef{Namespace: "n", Name: "a"}, tok); !errors.Is(err, a2a.ErrUnauthenticated) {
		t.Fatalf("401: %v", err)
	}
	status = http.StatusForbidden
	if _, err = g.FetchCard(context.Background(), AgentRef{Namespace: "n", Name: "a"}, tok); !errors.Is(err, a2a.ErrUnauthorized) {
		t.Fatalf("403: %v", err)
	}
}

func TestClientOperationsThroughTheGateway(t *testing.T) {
	k := newKagentStub(t)
	snapshot := &a2a.Task{ID: "t1", ContextID: "c1", Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}
	k.onStream("SendStreamingMessage", func(_ context.Context, c *rpcCall, emit func(a2a.Event)) {
		if m := c.message(t); m.Parts[0].Text() != "hi" {
			t.Errorf("text = %q", m.Parts[0].Text())
		}
		emit(snapshot)
	})
	k.onStream("SubscribeToTask", func(_ context.Context, c *rpcCall, emit func(a2a.Event)) {
		if c.taskID() != "t1" {
			t.Errorf("subscribed to %q", c.taskID())
		}
		emit(snapshot)
	})
	k.on("GetTask", func(*rpcCall) (any, int) { return snapshot, 0 })
	k.on("CancelTask", func(*rpcCall) (any, int) {
		return &a2a.Task{ID: "t1", ContextID: "c1", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}, 0
	})
	c := k.gateway(t).Agent(AgentRef{Namespace: "ai-agents", Name: "cluster-doctor"}, func(context.Context) (string, error) { return "jwt", nil })
	ctx := context.Background()

	n := 0
	for ev, err := range c.Stream(ctx, SendParams{Text: "hi"}) {
		if err != nil {
			t.Fatal(err)
		}
		if ev.TaskInfo().TaskID != "t1" {
			t.Fatalf("event %T", ev)
		}
		n++
	}
	for ev, err := range c.Subscribe(ctx, "t1") {
		if err != nil || ev == nil {
			t.Fatal(err)
		}
		n++
	}
	if task, err := c.GetTask(ctx, "t1"); err != nil || task.Status.State != a2a.TaskStateWorking {
		t.Fatalf("get: %v %v", task, err)
	}
	if task, err := c.Cancel(ctx, "t1"); err != nil || task.Status.State != a2a.TaskStateCanceled {
		t.Fatalf("cancel: %v %v", task, err)
	}
	if n != 2 {
		t.Fatalf("events = %d", n)
	}
	for _, call := range k.calls {
		requireHeaders(t, call, "jwt")
	}
}

func TestGatewayRefusalsMapToChatErrors(t *testing.T) {
	k := newKagentStub(t)
	k.onStream("SendStreamingMessage", func(context.Context, *rpcCall, func(a2a.Event)) {})
	status := http.StatusTooManyRequests
	k.reject = func(*rpcCall) int { return status }
	tok := func(context.Context) (string, error) { return "jwt", nil }
	c := k.gateway(t).Agent(AgentRef{Namespace: "n", Name: "a"}, tok)

	advisory := http.Header{"X-Ratelimit-Limit": {"2000000"}, "X-Ratelimit-Remaining": {"1500000"}, "X-Ratelimit-Reset": {"3600"}}
	spent := http.Header{"X-Ratelimit-Limit": {"2000000"}, "X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"3600"}}
	for _, tc := range []struct {
		status int
		header http.Header
		body   string
		want   harnessv1.ChatErrorCode
	}{
		// The body decides. The limiter's rewritten denial names the budget, with or without headers.
		{http.StatusTooManyRequests, spent, `{"error":{"code":"budget_reached"}}`, harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED},
		{http.StatusTooManyRequests, nil, `{"error":{"code":"budget_reached"}}`, harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED},
		// A bare limiter denial has no body: the headers show the allowance spent.
		{http.StatusTooManyRequests, spent, "", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED},
		// The gateway stamps its advisory headers on every response, a provider's 429 included.
		{http.StatusTooManyRequests, advisory, `{"error":{"message":"Rate limit reached for requests","type":"rate_limit_error"}}`, harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED},
		{http.StatusTooManyRequests, spent, `{"error":{"message":"Rate limit reached for requests"}}`, harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED},
		{http.StatusTooManyRequests, advisory, "", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED},
		{http.StatusTooManyRequests, http.Header{"X-Ratelimit-Limit-Requests": {"60"}}, "", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED},
		{http.StatusTooManyRequests, nil, "", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_RATE_LIMITED},
		{http.StatusUnauthorized, nil, "", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED},
		{http.StatusForbidden, nil, "", harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER},
	} {
		status, want := tc.status, tc.want
		code := status
		k.rejectHeader, k.rejectBody = tc.header, tc.body
		k.reject = func(*rpcCall) int { return code }
		var got error
		for _, err := range c.Stream(context.Background(), SendParams{Text: "x"}) {
			got = err
		}
		ce := ChatErrorFromError(got)
		if ce == nil || ce.GetCode() != want || ce.GetMessage() == "" {
			t.Errorf("%d -> %v (%v)", status, ce, got)
		}
	}

	noToken := k.gateway(t).Agent(AgentRef{Namespace: "n", Name: "a"}, func(context.Context) (string, error) { return "", errors.New("signed out") })
	var got error
	for _, err := range noToken.Stream(context.Background(), SendParams{Text: "x"}) {
		got = err
	}
	if !errors.Is(got, ErrNoToken) {
		t.Fatalf("no token: %v", got)
	}
}

func TestAlreadyDecidedDetection(t *testing.T) {
	err := fmt.Errorf("task in a terminal state \"TASK_STATE_COMPLETED\": %w", a2a.ErrUnsupportedOperation)
	if !IsAlreadyDecided(err) || IsAlreadyDecided(a2a.ErrUnsupportedOperation) || IsAlreadyDecided(errors.New("x")) {
		t.Fatal("-32004 on a terminal task is 'already decided', other unsupported operations are not")
	}
}

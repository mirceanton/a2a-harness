package generic_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	a2apkg "github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/chats"
	"github.com/mirceanton/a2a-harness/backend/internal/chats/generic"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

// A request as the stub Kagent saw it.
type seen struct {
	Authorization string
	ContextID     string
	Text          string
	Config        map[string]any
}

// stubAgent plays the generic agent behind Kagent: it records what it receives and answers with a short reply,
// or, for the message "connect", with the failure the real agent gives when an MCP server is not connected.
type stubAgent struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []seen
	n    int
}

func (s *stubAgent) all() []seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seen(nil), s.reqs...)
}

func (s *stubAgent) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Message a2a.Message `json:"message"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &req)
	if req.Method != "SendStreamingMessage" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"method not found"}}`, req.ID)
		return
	}
	m := req.Params.Message
	cfg, _ := m.Metadata[generic.MetadataKey].(map[string]any)
	s.mu.Lock()
	s.n++
	taskID, ctxID := fmt.Sprintf("task-%d", s.n), m.ContextID
	if ctxID == "" {
		ctxID = "ctx-1"
	}
	s.reqs = append(s.reqs, seen{r.Header.Get("Authorization"), m.ContextID, m.Parts[0].Text(), cfg})
	s.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(ev a2a.Event) {
		b, _ := json.Marshal(a2a.StreamResponse{Event: ev})
		_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n\n", req.ID, b)
		w.(http.Flusher).Flush()
	}
	emit(&a2a.Task{ID: a2a.TaskID(taskID), ContextID: ctxID, Status: a2a.TaskStatus{State: a2a.TaskStateSubmitted}})
	if m.Parts[0].Text() == "connect" {
		fail := a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("gh is not connected: connect it in Connected apps first"),
			a2a.NewDataPart(map[string]any{"error": map[string]any{"code": "not_connected", "message": "gh is not connected: connect it in Connected apps first",
				"server": "gh", "connect_url": "https://harness.test/connect?gh"}}))
		emit(&a2a.TaskStatusUpdateEvent{TaskID: a2a.TaskID(taskID), ContextID: ctxID, Status: a2a.TaskStatus{State: a2a.TaskStateFailed, Message: fail}})
		return
	}
	art := &a2a.Artifact{ID: a2a.ArtifactID("art-" + taskID), Parts: a2a.ContentParts{a2a.NewTextPart("ok")}}
	emit(&a2a.TaskArtifactUpdateEvent{TaskID: a2a.TaskID(taskID), ContextID: ctxID, Artifact: art, LastChunk: true})
	emit(&a2a.Task{ID: a2a.TaskID(taskID), ContextID: ctxID, Artifacts: []*a2a.Artifact{art}, Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}})
}

type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	stub   *stubAgent
	chat   harnessv1connect.ChatServiceClient
	agents harnessv1connect.AgentServiceClient
	user   uuid.UUID
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	sch := fmt.Sprintf("harness_t17_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+sch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+sch+" CASCADE")
		admin.Close()
	})
	u, _ := url.Parse(dsn)
	q := u.Query()
	q.Set("search_path", sch)
	u.RawQuery = q.Encode()
	if err = database.Migrate(ctx, u.String(), "up"); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	user, err := db.New(pool).CreateUser(ctx, db.CreateUserParams{KeycloakSubject: "u-" + uuid.NewString(), DisplayName: "u", Email: "u@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	userID := uuid.UUID(user.ID.Bytes)

	stub := &stubAgent{}
	stub.srv = httptest.NewServer(http.HandlerFunc(stub.serve))
	t.Cleanup(stub.srv.Close)
	t.Setenv("HARNESS_GATEWAY_A2A_URL", stub.srv.URL)
	t.Setenv("HARNESS_DATABASE_URL", u.String())

	deps := app.Deps{Config: &config.Config{Environment: "development", DatabaseURL: u.String()}, Logger: slog.New(slog.DiscardHandler),
		DB: &database.Database{Pool: pool, Queries: db.New(pool)}, Mode: "api"}
	reg := app.NewRegistry(deps)
	a2aModule := a2apkg.NewModule()
	g := generic.NewWithConfig(func() generic.Runner {
		if tr := a2aModule.Tracker(); tr != nil {
			return tr
		}
		return nil
	}, generic.Config{
		Agent:      a2apkg.AgentRef{Namespace: "ai-agents", Name: "generic-agent"},
		Models:     []generic.Option{{ID: "model-a", Name: "Model A"}, {ID: "model-b"}},
		MCPServers: []generic.Option{{ID: "echo", Name: "Echo", CredentialMode: "agent"}, {ID: "gh", Name: "GitHub", CredentialMode: "user"}},
	})
	gvr := schema2("agents")
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "AgentList", {Group: gvr.Group, Version: gvr.Version, Resource: "remotemcpservers"}: "RemoteMCPServerList", {Group: gvr.Group, Version: gvr.Version, Resource: "modelconfigs"}: "ModelConfigList"})
	token := func(context.Context) (string, error) { return "user-token", nil }
	catalogModule := catalog.NewModule(catalog.WithDynamicClient(dyn), catalog.WithPickers(g), catalog.WithTokenSource(token))
	chatModule := chats.NewModule(a2aModule, catalogModule,
		chats.WithModelChatSender(g),
		chats.WithIdentity(func(context.Context) (chats.Identity, error) {
			return chats.Identity{UserID: userID, Token: func() (string, error) { return "user-token", nil }}, nil
		}))
	// g is not registered: it takes its configuration from the test, not the environment.
	for _, m := range []app.Module{a2aModule, catalogModule, chatModule} {
		if err = m.Register(ctx, deps, reg); err != nil {
			t.Fatalf("%s: %v", m.Name(), err)
		}
	}
	srv := httptest.NewServer(reg.Handler("api"))
	t.Cleanup(srv.Close)
	return &env{t: t, pool: pool, stub: stub, user: userID,
		chat:   harnessv1connect.NewChatServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL+"/api", connecthttp.WithReadMaxBytes(0)))),
		agents: harnessv1connect.NewAgentServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL+"/api", connecthttp.WithReadMaxBytes(0))))}
}

func schema2(resource string) schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: catalog.Group, Version: catalog.Version, Resource: resource}
}

func modelTarget(id string, servers ...string) *harnessv1.Target {
	return &harnessv1.Target{Target: &harnessv1.Target_Model{Model: &harnessv1.ModelTarget{ModelId: id, McpServerIds: servers}}}
}

func (e *env) newChat(target *harnessv1.Target) string {
	e.t.Helper()
	resp, err := e.chat.CreateChat(context.Background(), &harnessv1.CreateChatRequest{Target: target})
	if err != nil {
		e.t.Fatal(err)
	}
	return resp.Chat.Id
}

func (e *env) send(chat, text string, target *harnessv1.Target) error {
	_, err := e.chat.SendMessage(context.Background(), &harnessv1.SendMessageRequest{
		ChatId: chat, Target: target, Parts: []*harnessv1.Part{{Content: &harnessv1.Part_Text{Text: text}}}})
	return err
}

// settled waits until the chat has no open task.
func (e *env) settled(chat string) {
	e.t.Helper()
	id := uuid.MustParse(chat)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if open, err := db.New(e.pool).HasOpenTask(context.Background(), pgUUID(id)); err == nil && !open {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatal("the turn did not finish")
}

func (e *env) events(chat string) []*harnessv1.ChatEvent {
	e.t.Helper()
	resp, err := e.chat.GetChat(context.Background(), &harnessv1.GetChatRequest{ChatId: chat})
	if err != nil {
		e.t.Fatal(err)
	}
	return resp.Events
}

func TestModelChatReachesTheGenericAgentWithConfigAndToken(t *testing.T) {
	e := newEnv(t)
	chat := e.newChat(modelTarget("model-a", "echo"))

	if err := e.send(chat, "hello", nil); err != nil {
		t.Fatal(err)
	}
	e.settled(chat)

	reqs := e.stub.all()
	if len(reqs) != 1 {
		t.Fatalf("requests = %+v", reqs)
	}
	r := reqs[0]
	if r.Authorization != "Bearer user-token" || r.Text != "hello" || r.ContextID != "" {
		t.Fatalf("request = %+v", r)
	}
	if !jsonEqual(r.Config, map[string]any{"model": "model-a", "mcpServers": []string{"echo"}}) {
		t.Fatalf("config = %v", r.Config)
	}
}

func TestModelAndServersChangeBetweenTurnsInOneContext(t *testing.T) {
	e := newEnv(t)
	chat := e.newChat(modelTarget("model-a", "echo"))
	if err := e.send(chat, "one", nil); err != nil {
		t.Fatal(err)
	}
	e.settled(chat)
	if err := e.send(chat, "two", modelTarget("model-b", "echo", "gh")); err != nil {
		t.Fatal(err)
	}
	e.settled(chat)
	if err := e.send(chat, "three", nil); err != nil { // no target: the stored (changed) one applies
		t.Fatal(err)
	}
	e.settled(chat)

	reqs := e.stub.all()
	if len(reqs) != 3 {
		t.Fatalf("requests = %+v", reqs)
	}
	for i, want := range []map[string]any{
		{"model": "model-a", "mcpServers": []string{"echo"}},
		{"model": "model-b", "mcpServers": []string{"echo", "gh"}},
		{"model": "model-b", "mcpServers": []string{"echo", "gh"}},
	} {
		if !jsonEqual(reqs[i].Config, want) {
			t.Fatalf("turn %d config = %v, want %v", i, reqs[i].Config, want)
		}
	}
	if reqs[0].ContextID != "" || reqs[1].ContextID != "ctx-1" || reqs[2].ContextID != "ctx-1" {
		t.Fatalf("history must stay in one context: %q %q %q", reqs[0].ContextID, reqs[1].ContextID, reqs[2].ContextID)
	}
}

func TestOutsideTheAllowlistIsRefusedAndNothingIsSent(t *testing.T) {
	e := newEnv(t)
	if _, err := e.chat.CreateChat(context.Background(), &harnessv1.CreateChatRequest{Target: modelTarget("gpt-9")}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("model: %v", err)
	}
	chat := e.newChat(modelTarget("model-a"))
	if err := e.send(chat, "x", modelTarget("model-a", "shell")); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("server: %v", err)
	}
	if len(e.stub.all()) != 0 {
		t.Fatal("a refused turn reached the agent")
	}
	// the chat is untouched: a valid send still works
	if err := e.send(chat, "x", nil); err != nil {
		t.Fatal(err)
	}
}

func TestNotConnectedFromTheAgentBecomesAnActionableError(t *testing.T) {
	e := newEnv(t)
	chat := e.newChat(modelTarget("model-a", "gh"))
	if err := e.send(chat, "connect", nil); err != nil {
		t.Fatal(err)
	}
	e.settled(chat)

	var errs []*harnessv1.ChatError
	for _, ev := range e.events(chat) {
		if ce := ev.GetError(); ce != nil {
			errs = append(errs, ce)
		}
	}
	if len(errs) != 1 {
		t.Fatalf("errors = %v", errs)
	}
	ce := errs[0]
	if ce.Code != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED || ce.AppId != "gh" || ce.ConnectUrl != "https://harness.test/connect?gh" || !strings.Contains(ce.Message, "not connected") {
		t.Fatalf("error = %v", ce)
	}
}

func TestPickersListTheAllowlist(t *testing.T) {
	e := newEnv(t)
	models, err := e.agents.ListModels(context.Background(), &harnessv1.ListModelsRequest{})
	if err != nil || len(models.Models) != 2 || models.Models[0].Id != "model-a" || models.Models[0].DisplayName != "Model A" {
		t.Fatalf("models: %v %v", models, err)
	}
	servers, err := e.agents.ListMcpServers(context.Background(), &harnessv1.ListMcpServersRequest{})
	if err != nil || len(servers.Servers) != 2 || servers.Servers[1].Id != "gh" || servers.Servers[1].CredentialMode != "user" {
		t.Fatalf("servers: %v %v", servers, err)
	}
}

func TestLeadingMentionOnlyTargetsAnAgentInANewChat(t *testing.T) {
	e := newEnv(t)
	// The catalog is empty here, so "@x" is refused instead of becoming plain text: the mention is parsed.
	chat := e.newChat(modelTarget("model-a"))
	if err := e.send(chat, "@cluster-doctor check", nil); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("mention in a new chat: %v", err)
	}
	if err := e.send(chat, "hello", nil); err != nil {
		t.Fatal(err)
	}
	e.settled(chat)
	// After the first message the target is locked: a leading @ is plain text for the model.
	if err := e.send(chat, "@cluster-doctor check", nil); err != nil {
		t.Fatalf("mention in a started chat: %v", err)
	}
	e.settled(chat)
	reqs := e.stub.all()
	if len(reqs) != 2 || reqs[1].Text != "@cluster-doctor check" {
		t.Fatalf("requests = %+v", reqs)
	}
}

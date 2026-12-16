package chats

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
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
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
)

// ---- Postgres ---------------------------------------------------------------------------------------------

type testDB struct {
	pool *pgxpool.Pool
	q    *db.Queries
	dsn  string
}

func newTestDB(t *testing.T) *testDB {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("harness_t11_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	if err = database.Migrate(ctx, u.String(), "up"); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &testDB{pool: pool, q: db.New(pool), dsn: u.String()}
}

func (d *testDB) user(t *testing.T, name string) uuid.UUID {
	t.Helper()
	u, err := d.q.CreateUser(context.Background(), db.CreateUserParams{KeycloakSubject: name + "-" + uuid.NewString(), DisplayName: name, Email: name + "@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return fromPG(u.ID)
}

// ---- stub Kagent -----------------------------------------------------------------------------------------

type stubKagent struct {
	srv *httptest.Server

	mu        sync.Mutex
	texts     []string
	contexts  []string
	cancelled []string
	gate      chan struct{} // when set, turns stall after "working" until it is closed or the task is cancelled
	reject    int           // when set, every send answers this HTTP status
	n         int
	cancelCh  map[string]chan struct{}
}

func newStub(t *testing.T) *stubKagent {
	s := &stubKagent{cancelCh: map[string]chan struct{}{}}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *stubKagent) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.texts...)
}

func (s *stubKagent) setGate(g chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gate = g
}

func (s *stubKagent) serve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	switch req.Method {
	case "SendStreamingMessage":
		var p struct {
			Message a2a.Message `json:"message"`
		}
		_ = json.Unmarshal(req.Params, &p)
		s.mu.Lock()
		if s.reject != 0 {
			status := s.reject
			s.mu.Unlock()
			if status == http.StatusTooManyRequests {
				w.Header().Set("X-RateLimit-Remaining", "0") // the limiter's denial: allowance spent, no body
			}
			w.WriteHeader(status)
			return
		}
		s.n++
		taskID, contextID := fmt.Sprintf("task-%d", s.n), p.Message.ContextID
		if contextID == "" {
			contextID = fmt.Sprintf("ctx-%d", s.n)
		}
		s.texts = append(s.texts, p.Message.Parts[0].Text())
		s.contexts = append(s.contexts, p.Message.ContextID)
		gate := s.gate
		cancel := make(chan struct{})
		s.cancelCh[taskID] = cancel
		s.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		emit := func(ev a2a.Event) {
			b, _ := json.Marshal(a2a.StreamResponse{Event: ev})
			_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n\n", req.ID, b)
			w.(http.Flusher).Flush()
		}
		emit(&a2a.Task{ID: a2a.TaskID(taskID), ContextID: contextID, Status: a2a.TaskStatus{State: a2a.TaskStateSubmitted}})
		emit(&a2a.TaskStatusUpdateEvent{TaskID: a2a.TaskID(taskID), ContextID: contextID, Status: a2a.TaskStatus{State: a2a.TaskStateWorking}})
		if gate != nil {
			select {
			case <-gate:
			case <-cancel:
				emit(&a2a.TaskStatusUpdateEvent{TaskID: a2a.TaskID(taskID), ContextID: contextID, Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}})
				return
			case <-r.Context().Done():
				return
			}
		}
		art := &a2a.Artifact{ID: a2a.ArtifactID("art-" + taskID), Parts: a2a.ContentParts{a2a.NewTextPart("ok")}}
		emit(&a2a.TaskArtifactUpdateEvent{TaskID: a2a.TaskID(taskID), ContextID: contextID, Artifact: art, LastChunk: true})
		emit(&a2a.Task{ID: a2a.TaskID(taskID), ContextID: contextID, Artifacts: []*a2a.Artifact{art}, Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}})
	case "CancelTask":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(req.Params, &p)
		s.mu.Lock()
		s.cancelled = append(s.cancelled, p.ID)
		if ch := s.cancelCh[p.ID]; ch != nil {
			close(ch)
			delete(s.cancelCh, p.ID)
		}
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		b, _ := json.Marshal(&a2a.Task{ID: a2a.TaskID(p.ID), ContextID: "ctx", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}})
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, b)
	default:
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"method not found"}}`, req.ID)
	}
}

// ---- service environment ---------------------------------------------------------------------------------

type fakeAgents map[string]catalog.Entry

func (f fakeAgents) Lookup(_ context.Context, name string) (catalog.Entry, error) {
	if e, ok := f[name]; ok {
		return e, nil
	}
	return catalog.Entry{}, catalog.ErrNotFound
}

func (f fakeAgents) LookupWithCard(ctx context.Context, name string, _ a2apkg.TokenSource) (catalog.Entry, error) {
	return f.Lookup(ctx, name)
}

type fakeModels struct {
	mu    sync.Mutex
	turns []ModelTurn
}

func (f *fakeModels) SendModelTurn(_ context.Context, t ModelTurn) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.turns = append(f.turns, t)
	return nil
}

type env struct {
	t       *testing.T
	db      *testDB
	stub    *stubKagent
	tracker *a2apkg.Tracker
	hub     *hub
	svc     *Service
	srv     *httptest.Server
	client  harnessv1connect.ChatServiceClient
	now     time.Time
	admins  map[uuid.UUID]bool
	conn    Connections      // the pre-flight check; nil leaves it off
	titles  TitleRegenerator // the #54 regeneration seam; nil leaves it off
}

type userKey struct{}

func (e *env) now0() time.Time { return e.now }

// newEnv builds the real service over Postgres, the real tracker and a stub Kagent.
func newEnv(t *testing.T, models ModelChatSender) *env {
	t.Helper()
	d := newTestDB(t)
	e := &env{t: t, db: d, stub: newStub(t), now: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC), admins: map[uuid.UUID]bool{}}
	gw, err := a2apkg.NewGateway(e.stub.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e.tracker = a2apkg.NewTracker(ctx, a2apkg.Options{Gateway: gw, Store: a2apkg.NewStore(d.pool, d.q),
		Backoff: func(int) time.Duration { return 10 * time.Millisecond }})
	t.Cleanup(e.tracker.Close)
	e.hub = newHub(d.dsn, slog.New(slog.DiscardHandler))
	go e.hub.run(ctx)
	agents := fakeAgents{
		"cluster-doctor": {Name: "cluster-doctor", Ref: a2apkg.AgentRef{Namespace: "ai-agents", Name: "cluster-doctor"}, Kind: harnessv1.AgentKind_AGENT_KIND_AGENT, Ready: true},
		"coordinator":    {Name: "coordinator", Ref: a2apkg.AgentRef{Namespace: "ai-agents", Name: "coordinator"}, Kind: harnessv1.AgentKind_AGENT_KIND_TEAM, Ready: true},
		"repo-engineer":  {Name: "repo-engineer", Ref: a2apkg.AgentRef{Namespace: "ai-agents", Name: "repo-engineer"}, Kind: harnessv1.AgentKind_AGENT_KIND_AGENT, Ready: true},
		"firefly": {Name: "firefly", Ref: a2apkg.AgentRef{Namespace: "ai-agents", Name: "firefly"}, Kind: harnessv1.AgentKind_AGENT_KIND_AGENT, Ready: true,
			UserMCPServers: []string{"firefly-user", "utils"}},
		"starting": {Name: "starting", Ref: a2apkg.AgentRef{Namespace: "ai-agents", Name: "starting"}, Ready: false},
	}
	e.svc = New(Config{
		Pool: d.pool, Models: models, Now: e.now0, Heartbeat: time.Hour,
		Agents:      func() Agents { return agents },
		Runner:      func() Runner { return e.tracker },
		Connections: func() Connections { return e.conn },
		Titles:      func() TitleRegenerator { return e.titles },
		Identity: func(ctx context.Context) (Identity, error) {
			id, ok := ctx.Value(userKey{}).(uuid.UUID)
			if !ok {
				return Identity{}, fmt.Errorf("no user")
			}
			return Identity{UserID: id, IsAdmin: e.admins[id], Token: func() (string, error) { return "user-token", nil }}, nil
		},
	}, e.hub)
	h := server.ServiceHandler(nil, func(s *connect.Server) {
		harnessv1connect.RegisterChatServiceHandler(s, e.svc)
	})
	mux := http.NewServeMux()
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u := r.Header.Get("X-Test-User"); u != "" {
			if id, err := uuid.Parse(u); err == nil {
				r = r.WithContext(context.WithValue(r.Context(), userKey{}, id))
			}
		}
		h.ServeHTTP(w, r)
	}))
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	e.client = harnessv1connect.NewChatServiceClient(connect.NewClient(connecthttp.NewTransport(e.srv.Client(), e.srv.URL, connecthttp.WithReadMaxBytes(0))))
	return e
}

// as sets the caller on a request.
func as[T any](ctx context.Context, user uuid.UUID, msg *T) (context.Context, *T) {
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set("X-Test-User", user.String())
	return ctx, msg
}

func (e *env) create(user uuid.UUID, target *harnessv1.Target) string {
	e.t.Helper()
	resp, err := e.client.CreateChat(as(context.Background(), user, &harnessv1.CreateChatRequest{Target: target}))
	if err != nil {
		e.t.Fatal(err)
	}
	return resp.Chat.Id
}

func agentOf(name string) *harnessv1.Target {
	return &harnessv1.Target{Target: &harnessv1.Target_Agent{Agent: &harnessv1.AgentTarget{Name: name}}}
}

func modelOf(id string, servers ...string) *harnessv1.Target {
	return &harnessv1.Target{Target: &harnessv1.Target_Model{Model: &harnessv1.ModelTarget{ModelId: id, McpServerIds: servers}}}
}

func text(s string) []*harnessv1.Part {
	return []*harnessv1.Part{{Content: &harnessv1.Part_Text{Text: s}}}
}

func (e *env) send(user uuid.UUID, chat, msg string) (*harnessv1.Message, error) {
	e.t.Helper()
	resp, err := e.client.SendMessage(as(context.Background(), user, &harnessv1.SendMessageRequest{ChatId: chat, Parts: text(msg)}))
	if err != nil {
		return nil, err
	}
	return resp.Message, nil
}

func (e *env) get(user uuid.UUID, chat string) *harnessv1.GetChatResponse {
	e.t.Helper()
	resp, err := e.client.GetChat(as(context.Background(), user, &harnessv1.GetChatRequest{ChatId: chat}))
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func code(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// finished waits until the chat's turn ended (no open task).
func (e *env) finished(chat string) {
	e.t.Helper()
	id := uuid.MustParse(chat)
	eventually(e.t, "turn to finish", func() bool {
		open, err := e.db.q.HasOpenTask(context.Background(), pg(id))
		return err == nil && !open
	})
}

func (e *env) messageCount(chat string) int {
	msgs, err := e.db.q.ListThreadMessages(context.Background(), pg(uuid.MustParse(chat)))
	if err != nil {
		e.t.Fatal(err)
	}
	return len(msgs)
}

// setActivity moves a chat's last activity, for grouping and paging tests.
func (e *env) setActivity(chat string, at time.Time) {
	_, err := e.db.pool.Exec(context.Background(), "UPDATE threads SET last_activity=$2 WHERE id=$1", uuid.MustParse(chat), at)
	if err != nil {
		e.t.Fatal(err)
	}
}

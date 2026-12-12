package approvals

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	a2ahttp "github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// ---- Postgres, one schema per test ------------------------------------------------------------------------

func newTestPool(t *testing.T) *pgxpool.Pool {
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
	schema := fmt.Sprintf("harness_t18_%d", time.Now().UnixNano())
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
	return pool
}

// ---- stub Kagent ------------------------------------------------------------------------------------------

type call struct {
	Method string
	Params json.RawMessage
	Header http.Header
}

func (c call) message(t *testing.T) *a2a.Message {
	t.Helper()
	var p struct {
		Message *a2a.Message `json:"message"`
	}
	if err := json.Unmarshal(c.Params, &p); err != nil {
		t.Fatal(err)
	}
	return p.Message
}

// hitl returns the HITL payload of the message sent with the call.
func (c call) hitl(t *testing.T) map[string]any {
	t.Helper()
	m := c.message(t)
	p, _ := m.Metadata[a2ahttp.HITLExtension].(map[string]any)
	if len(m.Extensions) != 1 || m.Extensions[0] != a2ahttp.HITLExtension {
		t.Errorf("message extensions = %v", m.Extensions)
	}
	if c.Header.Get("A2A-Extensions") != a2ahttp.HITLExtension {
		t.Errorf("A2A-Extensions = %q", c.Header.Get("A2A-Extensions"))
	}
	return p
}

type kagent struct {
	t   *testing.T
	srv *httptest.Server

	mu    sync.Mutex
	calls []call
	// stream answers SendStreamingMessage; unary answers the other methods. A non-empty errorBody is sent as a
	// JSON-RPC error instead.
	stream func(ctx context.Context, c call, emit func(a2a.Event)) (errorBody string)
	unary  func(c call) any
}

func newKagent(t *testing.T) *kagent {
	k := &kagent{t: t}
	k.srv = httptest.NewServer(http.HandlerFunc(k.serve))
	t.Cleanup(k.srv.Close)
	return k
}

func (k *kagent) gateway() *a2ahttp.Gateway {
	g, err := a2ahttp.NewGateway(k.srv.URL)
	if err != nil {
		k.t.Fatal(err)
	}
	return g
}

func (k *kagent) serve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c := call{Method: req.Method, Params: req.Params, Header: r.Header.Clone()}
	k.mu.Lock()
	k.calls = append(k.calls, c)
	stream, unary := k.stream, k.unary
	k.mu.Unlock()
	switch {
	case req.Method == "SendStreamingMessage" && stream != nil:
		flusher := w.(http.Flusher)
		var body string
		started := false
		start := func() {
			if !started {
				started = true
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				flusher.Flush()
			}
		}
		body = stream(r.Context(), c, func(ev a2a.Event) {
			start()
			b, err := json.Marshal(a2a.StreamResponse{Event: ev})
			if err != nil {
				k.t.Error(err)
				return
			}
			_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n\n", req.ID, b)
			flusher.Flush()
		})
		if body != "" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":%s}`, req.ID, body)
		}
	case unary != nil:
		b, _ := json.Marshal(unary(c))
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, b)
	default:
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"method not found"}}`, req.ID)
	}
}

func (k *kagent) callsOf(method string) []call {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []call
	for _, c := range k.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// resumes returns the calls that carried an answer for a paused task.
func (k *kagent) resumes(t *testing.T) []call {
	var out []call
	for _, c := range k.callsOf("SendStreamingMessage") {
		if c.message(t).TaskID != "" {
			out = append(out, c)
		}
	}
	return out
}

const terminalError = `{"code":-32004,"message":"task in a terminal state \"TASK_STATE_COMPLETED\": this operation is not supported"}`

// ---- captured S2/S3 payloads --------------------------------------------------------------------------------

// capture loads events recorded against a real Kagent (the a2a package's fixtures) with their ids rewritten.
func capture(t *testing.T, name, taskID, contextID string) []a2a.Event {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "a2a", "testdata", name))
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
			t.Fatal(err)
		}
		switch e := sr.Event.(type) {
		case *a2a.Task:
			e.ID, e.ContextID = a2a.TaskID(taskID), contextID
		case *a2a.TaskStatusUpdateEvent:
			e.TaskID, e.ContextID = a2a.TaskID(taskID), contextID
		case *a2a.TaskArtifactUpdateEvent:
			e.TaskID, e.ContextID = a2a.TaskID(taskID), contextID
		}
		events = append(events, sr.Event)
	}
	return events
}

func emitAll(events []a2a.Event, emit func(a2a.Event)) {
	for _, ev := range events {
		emit(ev)
	}
}

// ---- environment ------------------------------------------------------------------------------------------

type notice struct {
	owner, approval, thread uuid.UUID
	title                   string
}

type notifier struct {
	mu   sync.Mutex
	list []notice
}

func (n *notifier) ApprovalNeeded(_ context.Context, owner, approval, thread uuid.UUID, title string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.list = append(n.list, notice{owner, approval, thread, title})
	return nil
}

func (n *notifier) all() []notice {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]notice(nil), n.list...)
}

type env struct {
	t        *testing.T
	pool     *pgxpool.Pool
	q        *db.Queries
	k        *kagent
	tracker  *a2ahttp.Tracker
	svc      *Service
	notifier *notifier
	now      time.Time
	mu       sync.Mutex
}

// newEnv wires the real tracker to a stub Kagent with the approvals service observing it.
func newEnv(t *testing.T, mut func(*Config)) *env {
	t.Helper()
	e := &env{t: t, pool: newTestPool(t), k: newKagent(t), notifier: &notifier{}, now: time.Now()}
	e.q = db.New(e.pool)
	cfg := Config{Pool: e.pool, Notifier: e.notifier, Now: e.clock, Responder: func() Responder { return e.tracker }}
	if mut != nil {
		mut(&cfg)
	}
	e.svc = New(cfg)
	e.tracker = a2ahttp.NewTracker(context.Background(), a2ahttp.Options{Gateway: e.k.gateway(), Store: a2ahttp.NewStore(e.pool, e.q),
		Lease: 150 * time.Millisecond, ReconcileInterval: time.Hour, Backoff: func(int) time.Duration { return 10 * time.Millisecond },
		MaxRunDuration: time.Minute, Tokens: tokens{}})
	e.tracker.AddObserver(e.svc)
	t.Cleanup(e.tracker.Close)
	return e
}

func (e *env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

// advance moves the service's clock.
func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

// tokens gives every user a token, as the session store would, so background expiry can talk to the gateway.
type tokens struct{}

func (tokens) TokenForUser(context.Context, uuid.UUID) (string, error) { return "user-token", nil }

func (e *env) user(name string) uuid.UUID {
	e.t.Helper()
	u, err := e.q.CreateUser(context.Background(), db.CreateUserParams{KeycloakSubject: name + "-" + uuid.NewString(), DisplayName: name, Email: name + "@example.com"})
	if err != nil {
		e.t.Fatal(err)
	}
	return fromPG(u.ID)
}

func (e *env) thread(owner uuid.UUID, agent string) uuid.UUID {
	e.t.Helper()
	th, err := e.q.CreateThread(context.Background(), db.CreateThreadParams{OwnerID: pg(owner), TargetKind: "AGENT",
		AgentName: pgtype.Text{String: agent, Valid: true}, Target: []byte(`{}`), McpServerIds: []byte(`[]`), Title: "t", Origin: "CHAT"})
	if err != nil {
		e.t.Fatal(err)
	}
	return fromPG(th.ID)
}

func who(id uuid.UUID) Identity {
	return Identity{UserID: id, Token: func() (string, error) { return "tok", nil }}
}

func admin(id uuid.UUID) Identity {
	i := who(id)
	i.IsAdmin = true
	return i
}

// pause runs a turn of the agent until it pauses and returns the stored approval.
func (e *env) pause(owner, thread uuid.UUID, agent string) db.Approval {
	e.t.Helper()
	ctx := context.Background()
	run, err := e.tracker.Send(ctx, a2ahttp.Turn{Owner: owner, Thread: thread, Agent: a2ahttp.AgentRef{Namespace: "ai-agents", Name: agent}, AgentName: agent, Text: "go", Token: "tok"})
	if err != nil {
		e.t.Fatal(err)
	}
	if err = run.Wait(ctx); err != nil {
		e.t.Fatal(err)
	}
	return e.pending(thread)
}

// pending returns the single approval of the thread.
func (e *env) pending(thread uuid.UUID) db.Approval {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT a.id FROM approvals a JOIN tasks k ON k.id=a.task_id WHERE k.thread_id=$1`, thread)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var ids []pgtype.UUID
	for rows.Next() {
		var id pgtype.UUID
		if err := rows.Scan(&id); err != nil {
			e.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if len(ids) != 1 {
		e.t.Fatalf("approvals of the thread = %d, want 1", len(ids))
	}
	rec, err := e.svc.load(context.Background(), fromPG(ids[0]))
	if err != nil {
		e.t.Fatal(err)
	}
	return rec.Approval
}

func (e *env) state(id pgtype.UUID) string {
	e.t.Helper()
	rec, err := e.svc.load(context.Background(), fromPG(id))
	if err != nil {
		e.t.Fatal(err)
	}
	return rec.State
}

func (e *env) taskState(thread uuid.UUID, taskID string, owner uuid.UUID) string {
	e.t.Helper()
	row, err := e.q.GetOwnedTask(context.Background(), db.GetOwnedTaskParams{OwnerID: pg(owner), ThreadID: pg(thread), A2aTaskID: taskID})
	if err != nil {
		e.t.Fatal(err)
	}
	return row.State
}

func (e *env) audit(id pgtype.UUID) []string {
	e.t.Helper()
	rows, err := e.q.ListAuditLogForSubject(context.Background(), db.ListAuditLogForSubjectParams{SubjectType: "approval", SubjectID: fromPG(id).String(), Limit: 50})
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for i := len(rows) - 1; i >= 0; i-- {
		out = append(out, rows[i].Action)
	}
	return out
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

package a2a

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// ---- Postgres ---------------------------------------------------------------------------------------------

type testDB struct {
	pool  *pgxpool.Pool
	q     *db.Queries
	store *Store
}

// newTestDB creates an isolated schema, migrates it and returns a pool bound to it.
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
	schema := fmt.Sprintf("harness_t10_%d", time.Now().UnixNano())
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
	queries := db.New(pool)
	return &testDB{pool: pool, q: queries, store: NewStore(pool, queries)}
}

func (d *testDB) user(t *testing.T, name string) uuid.UUID {
	t.Helper()
	u, err := d.q.CreateUser(context.Background(), db.CreateUserParams{KeycloakSubject: name + "-" + uuid.NewString(), DisplayName: name, Email: name + "@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return fromPG(u.ID)
}

func (d *testDB) thread(t *testing.T, owner uuid.UUID, agent string) uuid.UUID {
	t.Helper()
	th, err := d.q.CreateThread(context.Background(), db.CreateThreadParams{OwnerID: pg(owner), TargetKind: "AGENT",
		AgentName: pgtype.Text{String: agent, Valid: true}, Target: []byte(`{}`), McpServerIds: []byte(`[]`), Title: "t", Origin: "CHAT"})
	if err != nil {
		t.Fatal(err)
	}
	return fromPG(th.ID)
}

func (d *testDB) task(t *testing.T, owner, thread uuid.UUID, taskID string) db.Task {
	t.Helper()
	row, err := d.store.OwnedTask(context.Background(), owner, thread, taskID)
	if err != nil {
		t.Fatalf("task %s: %v", taskID, err)
	}
	return row
}

// eventKinds returns the stored events of a thread as the compact signatures of kinds().
func (d *testDB) eventKinds(t *testing.T, thread uuid.UUID) []string {
	t.Helper()
	events, err := d.store.Events(context.Background(), thread)
	if err != nil {
		t.Fatal(err)
	}
	return kinds(events)
}

// eventually polls cond until it holds.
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

// ---- stub Kagent -----------------------------------------------------------------------------------------

type rpcCall struct {
	Method string
	ID     json.RawMessage
	Params json.RawMessage
	Header http.Header
}

// message decodes params.message of a send call.
func (c *rpcCall) message(t *testing.T) *a2a.Message {
	t.Helper()
	var p struct {
		Message *a2a.Message `json:"message"`
	}
	if err := json.Unmarshal(c.Params, &p); err != nil {
		t.Fatal(err)
	}
	return p.Message
}

func (c *rpcCall) config() *a2a.SendMessageConfig {
	var p struct {
		Config *a2a.SendMessageConfig `json:"configuration"`
	}
	_ = json.Unmarshal(c.Params, &p)
	return p.Config
}

func (c *rpcCall) taskID() string {
	var p struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(c.Params, &p)
	return p.ID
}

type kagentStub struct {
	t   *testing.T
	srv *httptest.Server

	mu     sync.Mutex
	calls  []rpcCall
	unary  map[string]func(*rpcCall) (any, int)
	stream map[string]func(ctx context.Context, c *rpcCall, emit func(a2a.Event))
	// reject, when set, answers a call with a bare HTTP status before any JSON-RPC handling.
	reject func(*rpcCall) int
	// rejectHeader is sent with a rejection (the gateway's rate-limit service adds x-ratelimit-* to its 429).
	rejectHeader http.Header
	rejectBody   string
}

func newKagentStub(t *testing.T) *kagentStub {
	k := &kagentStub{t: t, unary: map[string]func(*rpcCall) (any, int){}, stream: map[string]func(context.Context, *rpcCall, func(a2a.Event)){}}
	k.srv = httptest.NewServer(http.HandlerFunc(k.serve))
	t.Cleanup(k.srv.Close)
	return k
}

func (k *kagentStub) gateway(t *testing.T) *Gateway {
	g, err := NewGateway(k.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func (k *kagentStub) serve(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/agents/") {
		http.NotFound(w, r)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	call := rpcCall{Method: req.Method, ID: req.ID, Params: req.Params, Header: r.Header.Clone()}
	k.mu.Lock()
	k.calls = append(k.calls, call)
	unary, isUnary := k.unary[req.Method]
	stream, isStream := k.stream[req.Method]
	reject := k.reject
	k.mu.Unlock()
	if reject != nil {
		if status := reject(&call); status != 0 {
			for k, v := range k.rejectHeader {
				w.Header()[k] = v
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(k.rejectBody))
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case isStream:
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		stream(r.Context(), &call, func(ev a2a.Event) {
			b, err := json.Marshal(a2a.StreamResponse{Event: ev})
			if err != nil {
				k.t.Error(err)
				return
			}
			_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n\n", req.ID, b)
			w.(http.Flusher).Flush()
		})
	case isUnary:
		result, status := unary(&call)
		if status != 0 && status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		if e, ok := result.(rpcError); ok {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":%q}}`, req.ID, e.code, e.message)
			return
		}
		b, _ := json.Marshal(result)
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, b)
	default:
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"method not found"}}`, req.ID)
	}
}

func (k *kagentStub) on(method string, h func(*rpcCall) (any, int)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.unary[method] = h
}

// rpcError makes a unary handler answer with a JSON-RPC error instead of a result.
type rpcError struct {
	code    int
	message string
}

// onError answers every call of the method with a JSON-RPC error, for example
// -32001 (task not found) or -32002 (task not cancelable).
func (k *kagentStub) onError(method string, code int, message string) {
	k.on(method, func(*rpcCall) (any, int) { return rpcError{code: code, message: message}, 0 })
}

func (k *kagentStub) onStream(method string, h func(ctx context.Context, c *rpcCall, emit func(a2a.Event))) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.stream[method] = h
}

func (k *kagentStub) callsOf(method string) []rpcCall {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []rpcCall
	for _, c := range k.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// requireHeaders asserts the invariant headers of every gateway call (S1, S3).
func requireHeaders(t *testing.T, c rpcCall, token string) {
	t.Helper()
	if got := c.Header.Get("Authorization"); got != "Bearer "+token {
		t.Errorf("%s: Authorization = %q, want bearer %q", c.Method, got, token)
	}
	if got := c.Header.Get("A2A-Version"); got != ProtocolVersion {
		t.Errorf("%s: A2A-Version = %q", c.Method, got)
	}
	if got := c.Header.Get("A2A-Extensions"); got != HITLExtension {
		t.Errorf("%s: A2A-Extensions = %q", c.Method, got)
	}
}

// replay emits events with taskID/contextID rewritten, so a captured stream can be served for any turn.
func replay(t *testing.T, name, taskID, contextID string, emit func(a2a.Event)) {
	t.Helper()
	for _, ev := range retarget(loadEvents(t, name), taskID, contextID) {
		emit(ev)
	}
}

// retarget rewrites the ids of captured events so one capture can serve several tasks.
func retarget(events []a2a.Event, taskID, contextID string) []a2a.Event {
	for _, ev := range events {
		switch e := ev.(type) {
		case *a2a.Task:
			e.ID, e.ContextID = a2a.TaskID(taskID), contextID
		case *a2a.TaskStatusUpdateEvent:
			e.TaskID, e.ContextID = a2a.TaskID(taskID), contextID
		case *a2a.TaskArtifactUpdateEvent:
			e.TaskID, e.ContextID = a2a.TaskID(taskID), contextID
		}
	}
	return events
}

func newTracker(t *testing.T, d *testDB, g *Gateway, mut func(*Options)) *Tracker {
	t.Helper()
	o := Options{Gateway: g, Store: d.store, Lease: 150 * time.Millisecond, ReconcileInterval: 150 * time.Millisecond,
		Backoff: func(int) time.Duration { return 10 * time.Millisecond }, MaxRunDuration: time.Minute}
	if mut != nil {
		mut(&o)
	}
	tr := NewTracker(context.Background(), o)
	t.Cleanup(tr.Close)
	return tr
}

type staticTokens map[uuid.UUID]string

func (s staticTokens) TokenForUser(_ context.Context, id uuid.UUID) (string, error) {
	if tok, ok := s[id]; ok {
		return tok, nil
	}
	return "", ErrNoToken
}

type recorder struct {
	mu   sync.Mutex
	list []TaskInfo
}

func (r *recorder) TaskUpdated(_ context.Context, info TaskInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, info)
}

func (r *recorder) all() []TaskInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]TaskInfo(nil), r.list...)
}

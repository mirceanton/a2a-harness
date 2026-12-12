package automations

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/chats/generic"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

// newPool returns a pool on a schema of its own (migrated, dropped with the test).
func newPool(t *testing.T) *pgxpool.Pool {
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
	schema := fmt.Sprintf("harness_t22_%d", time.Now().UnixNano())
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

// ---- fakes -----------------------------------------------------------------------------------------------

type fakeAgents map[string]catalog.Entry

func (f fakeAgents) Lookup(_ context.Context, name string) (catalog.Entry, error) {
	if e, ok := f[name]; ok {
		return e, nil
	}
	return catalog.Entry{}, catalog.ErrNotFound
}

func entry(name string, kind harnessv1.AgentKind) catalog.Entry {
	return catalog.Entry{Name: name, Kind: kind, Ready: true, Ref: a2a.AgentRef{Namespace: "ai-agents", Name: name}}
}

type fakeRunner struct {
	mu       sync.Mutex
	turns    []a2a.Turn
	canceled []uuid.UUID
	sendErr  error
	cancel   error
}

func (r *fakeRunner) Send(_ context.Context, t a2a.Turn) (*a2a.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sendErr != nil {
		return nil, r.sendErr
	}
	r.turns = append(r.turns, t)
	return nil, nil
}

func (r *fakeRunner) Cancel(_ context.Context, _, thread uuid.UUID, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.canceled = append(r.canceled, thread)
	return r.cancel
}

func (r *fakeRunner) sent() []a2a.Turn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]a2a.Turn(nil), r.turns...)
}

type fakeTokens struct {
	mu  sync.Mutex
	err map[uuid.UUID]error
}

func (f *fakeTokens) TokenForUser(_ context.Context, id uuid.UUID) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err[id]; err != nil {
		return "", err
	}
	return "token-" + id.String(), nil
}

type note struct {
	kind, title, body string
	owner, thread     uuid.UUID
}

type notes struct {
	mu  sync.Mutex
	got []note
}

func (n *notes) add(x note) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.got = append(n.got, x)
	return nil
}

func (n *notes) RunFailed(_ context.Context, o, th uuid.UUID, title, body string) error {
	return n.add(note{"failed", title, body, o, th})
}

func (n *notes) RunFinished(_ context.Context, o, th uuid.UUID, title, body string) error {
	return n.add(note{"finished", title, body, o, th})
}

func (n *notes) all() []note {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]note(nil), n.got...)
}

// ---- environment -----------------------------------------------------------------------------------------

type env struct {
	t       *testing.T
	pool    *pgxpool.Pool
	q       *db.Queries
	jobs    *worker.Registry
	svc     *Service
	runner  *fakeRunner
	tokens  *fakeTokens
	notes   *notes
	sealer  *auth.Keyring
	mu      sync.Mutex
	now     time.Time
	generic *generic.Generic
	conn    Connections // the pre-flight check; nil leaves it off
}

var agents = fakeAgents{
	"gitops-fixer":            entry("gitops-fixer", harnessv1.AgentKind_AGENT_KIND_AGENT),
	"sre-team":                entry("sre-team", harnessv1.AgentKind_AGENT_KIND_TEAM),
	"firefly":                 withUserServers(entry("firefly", harnessv1.AgentKind_AGENT_KIND_AGENT), "firefly-user", "utils"),
	generic.DefaultAgent.Name: entry(generic.DefaultAgent.Name, harnessv1.AgentKind_AGENT_KIND_AGENT),
}

func testKeyring(t *testing.T) *auth.Keyring {
	t.Helper()
	k, err := auth.NewKeyring("active", map[string]string{"active": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := newPool(t)
	e := &env{t: t, pool: pool, q: db.New(pool), runner: &fakeRunner{}, tokens: &fakeTokens{err: map[uuid.UUID]error{}}, notes: &notes{},
		sealer: testKeyring(t), now: time.Date(2026, 12, 12, 9, 0, 5, 0, time.UTC), generic: generic.New(nil)}
	e.jobs = worker.NewRegistry()
	e.svc = e.newService(e.jobs)
	// Registered so that jobs can be inserted; the client is never started, tests run the workers' code directly.
	worker.RegisterWorker(e.jobs, &RunWorker{svc: e.svc})
	worker.RegisterWorker(e.jobs, &PolicyWorker{svc: e.svc})
	worker.RegisterWorker(e.jobs, &ScheduleWorker{svc: e.svc})
	if err := e.jobs.Build(context.Background(), pool, &worker.Config{}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) newService(jobs Jobs) *Service {
	return New(Config{Pool: e.pool, Jobs: jobs, Sealer: e.sealer, Agents: func() Agents { return agents }, Runner: func() Runner { return e.runner },
		Tokens: e.tokens, Notifier: e.notes, Connections: func() Connections { return e.conn }, CheckTarget: e.generic.CheckAutomationTarget, PublicURL: "https://harness.test",
		Now: e.clock, Logger: nil})
}

func (e *env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *env) setClock(t time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = t
}

func (e *env) user(name string) Identity {
	e.t.Helper()
	u, err := e.q.CreateUser(context.Background(), db.CreateUserParams{KeycloakSubject: name + "-" + uuid.NewString(), DisplayName: name, Email: name + "@example.com"})
	if err != nil {
		e.t.Fatal(err)
	}
	return Identity{UserID: fromPG(u.ID)}
}

func schedule24(name, cron, zone string) *harnessv1.Automation {
	return &harnessv1.Automation{Name: name, Trigger: &harnessv1.Automation_Schedule{Schedule: &harnessv1.ScheduleTrigger{Cron: cron, TimeZone: zone}},
		Target: &harnessv1.AgentTarget{Name: "gitops-fixer"}, PromptTemplate: "Report for {{ .scheduledDate }} ({{ .timeZone }})",
		Policy: harnessv1.AutomationPolicy_AUTOMATION_POLICY_READ_ONLY}
}

func webhookAuto(name string) *harnessv1.Automation {
	return &harnessv1.Automation{Name: name, Trigger: &harnessv1.Automation_Webhook{Webhook: &harnessv1.WebhookTrigger{}},
		Target: &harnessv1.AgentTarget{Name: "sre-team"}, PromptTemplate: "Alert {{ .commonLabels.alertname }}: {{ .alerts }}",
		Policy: harnessv1.AutomationPolicy_AUTOMATION_POLICY_APPROVAL_REQUIRED}
}

func (e *env) create(who Identity, a *harnessv1.Automation) (*harnessv1.Automation, string) {
	e.t.Helper()
	out, secret, err := e.svc.Create(context.Background(), who, a)
	if err != nil {
		e.t.Fatal(err)
	}
	return out, secret
}

// backdate makes an automation look like it was last edited a day ago, so schedule catch-up does not skip it.
func (e *env) backdate(id string) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), "UPDATE automations SET updated_at=$2 WHERE id=$1", id, e.clock().Add(-24*time.Hour)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) runs(automation string) []db.Run {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), "SELECT id FROM runs WHERE automation_id=$1 ORDER BY started_at,id", automation)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []db.Run
	for rows.Next() {
		var id [16]byte
		if err := rows.Scan(&id); err != nil {
			e.t.Fatal(err)
		}
		r, err := e.q.GetRun(context.Background(), pg(id))
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func (e *env) jobCount(kind string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM river_job WHERE kind=$1", kind).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// execute runs a queued run the way the worker would.
func (e *env) execute(r db.Run, payload string) {
	e.t.Helper()
	if err := e.svc.execute(context.Background(), fromPG(r.ID), []byte(payload)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) run(id [16]byte) db.Run {
	e.t.Helper()
	r, err := e.q.GetRun(context.Background(), pg(id))
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

var errNoSession = errors.New("no session")

func uuidOf(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func connectReq[T any](m *T) *connect.Request[T] { return connect.NewRequest(m) }

func withUserServers(e catalog.Entry, servers ...string) catalog.Entry {
	e.UserMCPServers = servers
	return e
}

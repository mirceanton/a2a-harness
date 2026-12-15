package mcp

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/automations"
	"github.com/mirceanton/a2a-harness/backend/internal/chats/generic"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// ---- test collaborators ----------------------------------------------------------------------------------------

type fakePickers struct {
	models  []*harnessv1.Model
	servers []*harnessv1.McpServer
}

func (f fakePickers) Models(context.Context) []*harnessv1.Model         { return f.models }
func (f fakePickers) McpServers(context.Context) []*harnessv1.McpServer { return f.servers }

type fakeJobs struct{ inserted []river.JobArgs }

func (f *fakeJobs) Insert(_ context.Context, args river.JobArgs, _ *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	f.inserted = append(f.inserted, args)
	return &rivertype.JobInsertResult{}, nil
}

func (f *fakeJobs) InsertTx(ctx context.Context, _ pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	return f.Insert(ctx, args, opts)
}

type fakeAgents map[string]catalog.Entry

func (f fakeAgents) Lookup(_ context.Context, name string) (catalog.Entry, error) {
	if e, ok := f[name]; ok {
		return e, nil
	}
	return catalog.Entry{}, catalog.ErrNotFound
}

type fakeRunner struct{}

func (fakeRunner) Send(context.Context, a2a.Turn) (*a2a.Run, error) { return nil, nil }
func (fakeRunner) Cancel(context.Context, uuid.UUID, uuid.UUID, string) error {
	return nil
}

type fakeTokens struct{}

func (fakeTokens) TokenForUser(_ context.Context, id uuid.UUID) (string, error) {
	return "token-" + id.String(), nil
}

type noopNotifier struct{}

func (noopNotifier) RunFailed(context.Context, uuid.UUID, uuid.UUID, string, string) error {
	return nil
}
func (noopNotifier) RunFinished(context.Context, uuid.UUID, uuid.UUID, string, string) error {
	return nil
}

// newTestPool returns a pool on a schema of its own (migrated, dropped with the test), the repo's pattern.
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
	schema := fmt.Sprintf("harness_mcp_%d", time.Now().UnixNano())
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

// createUser inserts a harness user, as the login flow would; automations reference it by owner id.
func createUser(t *testing.T, pool *pgxpool.Pool, subject string) uuid.UUID {
	t.Helper()
	u, err := db.New(pool).CreateUser(t.Context(), db.CreateUserParams{
		KeycloakSubject: subject, Username: subject, DisplayName: subject, Email: subject + "@example.test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return uuid.UUID(u.ID.Bytes)
}

func newAutomationService(t *testing.T, pool *pgxpool.Pool) (*automations.Service, *fakeJobs) {
	t.Helper()
	keyring, err := auth.NewKeyring("active", map[string]string{"active": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))})
	if err != nil {
		t.Fatal(err)
	}
	jobs := &fakeJobs{}
	agents := fakeAgents{
		"gitops-fixer": {Name: "gitops-fixer", Kind: harnessv1.AgentKind_AGENT_KIND_AGENT, Ready: true, Ref: a2a.AgentRef{Namespace: "ai-agents", Name: "gitops-fixer"}},
		"sre-team":     {Name: "sre-team", Kind: harnessv1.AgentKind_AGENT_KIND_TEAM, Ready: true, Ref: a2a.AgentRef{Namespace: "ai-agents", Name: "sre-team"}},
	}
	svc := automations.New(automations.Config{
		Pool: pool, Jobs: jobs, Sealer: keyring,
		Agents:      func() automations.Agents { return agents },
		Runner:      func() automations.Runner { return fakeRunner{} },
		Tokens:      fakeTokens{},
		Notifier:    noopNotifier{},
		CheckTarget: generic.New(nil).CheckAutomationTarget,
		PublicURL:   "https://harness.test",
	})
	return svc, jobs
}

// ---- endpoint and client ---------------------------------------------------------------------------------------

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newTestEndpoint serves the MCP handler behind the identity middleware, as the module does.
func newTestEndpoint(t *testing.T, svc services, users Users) (*httptest.Server, *fakeIssuer) {
	t.Helper()
	issuer := newFakeIssuer(t)
	server := newServer(svc, discardLogger())
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true,
	})
	mw := &identityMiddleware{verifier: issuer.verifier(t, "agentgateway"), users: users, settings: testSettings(), logger: discardLogger()}
	ts := httptest.NewServer(mw.wrap(handler))
	t.Cleanup(ts.Close)
	return ts, issuer
}

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

func connect(t *testing.T, ts *httptest.Server, issuer *fakeIssuer, subject string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.0"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             ts.URL,
		HTTPClient:           &http.Client{Transport: bearerTransport{base: http.DefaultTransport, token: issuer.token(t, userClaims(subject))}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func structured(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool error: %s", errorText(t, res))
	}
	m, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("structured content = %T (%v)", res.StructuredContent, res.StructuredContent)
	}
	return m
}

func errorText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if !res.IsError {
		t.Fatal("expected a tool error")
	}
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

// ---- tests -----------------------------------------------------------------------------------------------------

// The full tool surface is listed, introspection works through the caller's identity, and disabled collaborators
// answer with a clear tool error instead of a protocol failure.
func TestServerToolSurface(t *testing.T) {
	pickers := fakePickers{models: []*harnessv1.Model{{Id: "claude", DisplayName: "Claude"}}}
	ts, issuer := newTestEndpoint(t, services{pickers: pickers}, stubUsers{subject: "sub-alice", id: uuid.New()})
	cs := connect(t, ts, issuer, "sub-alice")

	list, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"list_models", "list_agents", "list_mcp_servers", "get_my_access", "get_usage", "search_docs",
		"get_agent_definition", "list_credential_references", "preview_agent_change", "open_agent_change", "get_agent_change",
		"list_automations", "get_automation", "create_automation", "update_automation", "delete_automation",
		"pause_automation", "test_automation", "list_automation_runs", "rotate_webhook_secret",
	}
	got := map[string]bool{}
	for _, tool := range list.Tools {
		got[tool.Name] = true
		if tool.InputSchema == nil {
			t.Errorf("%s: no input schema", tool.Name)
		}
	}
	for _, name := range want {
		if !got[name] {
			t.Errorf("tool %s missing", name)
		}
	}

	out := structured(t, call(t, cs, "list_models", nil))
	models, _ := out["models"].([]any)
	if len(models) != 1 {
		t.Fatalf("models = %v", out)
	}

	out = structured(t, call(t, cs, "search_docs", map[string]any{"query": "webhook secret"}))
	results, _ := out["results"].([]any)
	if len(results) == 0 {
		t.Fatal("search_docs returned nothing")
	}

	// Disabled collaborators: tool errors with actionable messages.
	for _, name := range []string{"list_agents", "get_my_access", "get_usage", "list_automations", "preview_agent_change"} {
		res := call(t, cs, name, map[string]any{"change": map[string]any{"operation": "create", "definition": map[string]any{"name": "x", "kind": "agent"}}})
		if !res.IsError {
			t.Errorf("%s: expected an unavailable error", name)
		}
	}

	// Input validation happens before any collaborator is touched.
	res := call(t, cs, "preview_agent_change", map[string]any{"change": map[string]any{"operation": "merge", "definition": map[string]any{"name": "x", "kind": "agent"}}})
	if text := errorText(t, res); !strings.Contains(text, "operation must be") {
		t.Errorf("validation error = %q", text)
	}
	res = call(t, cs, "search_docs", map[string]any{"query": ""})
	if text := errorText(t, res); !strings.Contains(text, "query is required") {
		t.Errorf("validation error = %q", text)
	}
}

// Without a valid caller token the endpoint refuses the MCP request itself.
func TestServerRequiresCallerToken(t *testing.T) {
	ts, _ := newTestEndpoint(t, services{}, stubUsers{subject: "sub-alice", id: uuid.New()})
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.0"}, nil)
	_, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: ts.URL, DisableStandaloneSSE: true}, nil)
	if err == nil {
		t.Fatal("connect without a token must fail")
	}
}

// Automation tools end to end against a real database: create, list, get, pause, update, test, runs, delete —
// always as the calling user, and never across owners.
func TestAutomationToolsEndToEnd(t *testing.T) {
	pool := newTestPool(t)
	svc, jobs := newAutomationService(t, pool)
	aliceID, bobID := createUser(t, pool, "sub-alice"), createUser(t, pool, "sub-bob")
	users := multiUsers{"sub-alice": aliceID, "sub-bob": bobID}
	ts, issuer := newTestEndpoint(t, services{automations: func() *automations.Service { return svc }}, users)
	alice := connect(t, ts, issuer, "sub-alice")
	bob := connect(t, ts, issuer, "sub-bob")

	created := structured(t, call(t, alice, "create_automation", map[string]any{"automation": map[string]any{
		"name": "Morning report", "schedule": map[string]any{"cron": "0 7 * * 1-5", "time_zone": "Europe/Bucharest"},
		"target": map[string]any{"name": "gitops-fixer"}, "prompt_template": "Report for {{ .scheduledDate }}",
	}}))
	a, _ := created["automation"].(map[string]any)
	if a == nil || a["id"] == "" || a["name"] != "Morning report" {
		t.Fatalf("created = %v", created)
	}
	id, _ := a["id"].(string)
	if a["policy"] != "AUTOMATION_POLICY_READ_ONLY" {
		t.Errorf("default policy = %v", a["policy"])
	}

	// The owner sees it; another user does not.
	out := structured(t, call(t, alice, "list_automations", nil))
	list, _ := out["automations"].([]any)
	if len(list) != 1 {
		t.Fatalf("alice's list = %v", out)
	}
	out = structured(t, call(t, bob, "list_automations", nil))
	if list, _ := out["automations"].([]any); len(list) != 0 {
		t.Fatalf("bob must see nothing, got %v", out)
	}
	res := call(t, bob, "get_automation", map[string]any{"automation_id": id})
	if text := errorText(t, res); !strings.Contains(text, "not found") {
		t.Errorf("cross-owner get = %q", text)
	}

	// Pause, update, test, runs.
	out = structured(t, call(t, alice, "pause_automation", map[string]any{"automation_id": id, "paused": true}))
	if a, _ := out["automation"].(map[string]any); a["paused"] != true {
		t.Errorf("pause = %v", out)
	}
	out = structured(t, call(t, alice, "update_automation", map[string]any{"automation": map[string]any{
		"id": id, "name": "Morning report v2", "schedule": map[string]any{"cron": "30 6 * * *"},
		"target": map[string]any{"name": "gitops-fixer"}, "prompt_template": "Report {{ .scheduledDate }}", "paused": true,
	}}))
	if a, _ := out["automation"].(map[string]any); a["name"] != "Morning report v2" {
		t.Errorf("update = %v", out)
	}
	out = structured(t, call(t, alice, "test_automation", map[string]any{"automation_id": id, "sample_payload": map[string]any{"scheduledDate": "2026-12-15"}}))
	run, _ := out["run"].(map[string]any)
	if run == nil || run["id"] == "" {
		t.Fatalf("test run = %v", out)
	}
	if len(jobs.inserted) == 0 {
		t.Error("test run must enqueue a job")
	}
	out = structured(t, call(t, alice, "list_automation_runs", map[string]any{"automation_id": id}))
	if runs, _ := out["runs"].([]any); len(runs) != 1 {
		t.Errorf("runs = %v", out)
	}

	// Delete, then it is gone for the owner too.
	structured(t, call(t, alice, "delete_automation", map[string]any{"automation_id": id}))
	res = call(t, alice, "get_automation", map[string]any{"automation_id": id})
	if text := errorText(t, res); !strings.Contains(text, "not found") {
		t.Errorf("get after delete = %q", text)
	}
}

// Webhook automations return their secret exactly once, on create and on rotate.
func TestWebhookSecretTools(t *testing.T) {
	pool := newTestPool(t)
	svc, _ := newAutomationService(t, pool)
	ts, issuer := newTestEndpoint(t, services{automations: func() *automations.Service { return svc }}, stubUsers{subject: "sub-alice", id: createUser(t, pool, "sub-alice")})
	cs := connect(t, ts, issuer, "sub-alice")

	created := structured(t, call(t, cs, "create_automation", map[string]any{"automation": map[string]any{
		"name": "alerts", "webhook": true, "target": map[string]any{"name": "sre-team", "kind": "team"},
		"prompt_template": "Alert {{ .commonLabels.alertname }}", "policy": "approval_required",
	}}))
	secret, _ := created["webhookSecret"].(string)
	if secret == "" {
		t.Fatalf("create must return the secret once: %v", created)
	}
	a, _ := created["automation"].(map[string]any)
	id, _ := a["id"].(string)

	out := structured(t, call(t, cs, "get_automation", map[string]any{"automation_id": id}))
	if _, ok := out["webhookSecret"]; ok {
		t.Error("get must never return the secret")
	}
	out = structured(t, call(t, cs, "rotate_webhook_secret", map[string]any{"automation_id": id}))
	rotated, _ := out["secret"].(string)
	if rotated == "" || rotated == secret {
		t.Errorf("rotate = %v", out)
	}
}

// multiUsers maps several subjects, for ownership tests.
type multiUsers map[string]uuid.UUID

func (m multiUsers) UserID(_ context.Context, subject string) (uuid.UUID, error) {
	if id, ok := m[subject]; ok {
		return id, nil
	}
	return uuid.Nil, errNoUser
}

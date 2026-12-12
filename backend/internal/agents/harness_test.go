package agents

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/github"
	"github.com/mirceanton/a2a-harness/backend/internal/github/githubtest"
	"github.com/mirceanton/a2a-harness/gitops/render"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

type testDB struct {
	pool *pgxpool.Pool
	q    *db.Queries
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
	schemaName := fmt.Sprintf("harness_t28_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schemaName+" CASCADE")
		admin.Close()
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	if err = database.Migrate(ctx, u.String(), "up"); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &testDB{pool: pool, q: db.New(pool)}
}

func (d *testDB) user(t *testing.T, name string, admin bool) Identity {
	t.Helper()
	u, err := d.q.CreateUser(context.Background(), db.CreateUserParams{KeycloakSubject: name + "-" + uuid.NewString(), DisplayName: name, Email: name + "@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return Identity{UserID: uuid.UUID(u.ID.Bytes), Username: name, IsAdmin: admin}
}

// ---- fake cluster ----------------------------------------------------------------------------------------------

var (
	gvrAgents = schema.GroupVersionResource{Group: "api.kagent.dev", Version: "v1alpha3", Resource: "agents"}
	gvrRemote = schema.GroupVersionResource{Group: "api.kagent.dev", Version: "v1alpha3", Resource: "remotemcpservers"}
	gvrModels = schema.GroupVersionResource{Group: "api.kagent.dev", Version: "v1alpha3", Resource: "modelconfigs"}
	listKinds = map[schema.GroupVersionResource]string{gvrAgents: "AgentList", gvrRemote: "RemoteMCPServerList", gvrModels: "ModelConfigList"}
)

func remoteServer(name, gw string, tools ...string) *unstructured.Unstructured {
	var disc []any
	for _, t := range tools {
		disc = append(disc, map[string]any{"name": t, "description": "does " + t + "\nsecond line"})
	}
	return &unstructured.Unstructured{Object: map[string]any{"apiVersion": "api.kagent.dev/v1alpha3", "kind": "RemoteMCPServer",
		"metadata": map[string]any{"name": name, "namespace": "ai-agents"},
		"spec":     map[string]any{"url": "https://mcp-gw.example/mcp/" + gw, "description": gw + " server"},
		"status":   map[string]any{"discoveredTools": disc}}}
}

// liveAgent is an Agent resource as the cluster serves it.
func liveAgent(name string, generation int64, ready bool, managed bool, conds ...map[string]any) *unstructured.Unstructured {
	labels := map[string]any{}
	if managed {
		labels["app.kubernetes.io/part-of"] = "harness"
	}
	status := "False"
	if ready {
		status = "True"
	}
	all := []any{map[string]any{"type": "Ready", "status": status, "message": "ready is " + status}}
	for _, c := range conds {
		all = append([]any{c}, all...)
	}
	return &unstructured.Unstructured{Object: map[string]any{"apiVersion": "api.kagent.dev/v1alpha3", "kind": "Agent",
		"metadata": map[string]any{"name": name, "namespace": "ai-agents", "generation": generation, "labels": labels,
			"annotations": map[string]any{"harness.mirceanton.com/kind": "agent"}},
		"spec":   map[string]any{"template": map[string]any{"inline": map[string]any{"description": name, "modelConfig": map[string]any{"name": name}}}},
		"status": map[string]any{"observedGeneration": generation, "conditions": all}}}
}

type cluster struct {
	dyn *dynamicfake.FakeDynamicClient
	cat *catalog.Catalog
}

func newCluster(objs ...runtime.Object) *cluster {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, objs...)
	return &cluster{dyn: dyn, cat: catalog.New(dyn, nil, catalog.Config{Namespaces: []string{"ai-agents"}, ListTTL: time.Nanosecond, Logger: slog.New(slog.DiscardHandler)})}
}

func (c *cluster) put(t *testing.T, o *unstructured.Unstructured) {
	t.Helper()
	res := c.dyn.Resource(gvrAgents).Namespace("ai-agents")
	if _, err := res.Get(context.Background(), o.GetName(), metaGet); err == nil {
		if _, err := res.Update(context.Background(), o, metaUpdate); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err := res.Create(context.Background(), o, metaCreate); err != nil {
		t.Fatal(err)
	}
}

// ---- environment -----------------------------------------------------------------------------------------------

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) advance(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type env struct {
	t     *testing.T
	db    *testDB
	gh    *githubtest.Server
	git   *github.Client
	cl    *cluster
	svc   *Service
	clock *clock
	admin Identity
	user  Identity
	who   Identity // the current caller
}

// seedFiles renders a base repository: one app-created agent (util-agent), a hand-written one (legacy), the
// aggregators and a SOPS secret.
func seedFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	add := func(prefix string, f render.Files) {
		for p, b := range f {
			files[prefix+"/"+p] = string(b)
		}
	}
	util, err := render.Agent(render.AgentInput{Name: "util-agent", Description: "Clock and calculator", Instructions: "Use the utils tools.", IconURL: "https://icons.example/u.png",
		MCPServers: []render.MCPServer{{Name: "utils", Tools: []render.Tool{{Name: "utils_get_current_datetime"}, {Name: "utils_calculate", RequireApproval: true}}}}}, render.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	add("agents/util-agent", util)
	legacy, err := render.Agent(render.AgentInput{Name: "legacy", Description: "Hand written", Instructions: "Old."}, render.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	add("agents/legacy", legacy)
	// A hand-written agent has no part-of label.
	files["agents/legacy/app/agent.yaml"] = stripLabel(files["agents/legacy/app/agent.yaml"])
	files["agents/kustomization.yaml"] = "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  # managed by hand and by the app\n  - ./legacy\n  - ./util-agent\n"
	files["secrets/api-key.sops.yaml"] = "apiVersion: v1\nkind: Secret\nmetadata:\n  name: jellyfin-api-key\n  namespace: ai-agents\nstringData:\n  key: ENC[AES256_GCM,data:x]\nsops: {}\n"
	return files
}

func stripLabel(s string) string {
	out := ""
	for _, l := range splitLines(s) {
		if l == "    app.kubernetes.io/part-of: harness" {
			continue
		}
		out += l + "\n"
	}
	return out
}

func splitLines(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == '\n' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := newTestDB(t)
	gh := githubtest.New(t, "mirceanton", "home-ops-agents", 900136, 53131225, seedFiles(t))
	git, err := github.New(github.Config{AppID: gh.AppID, InstallationID: gh.Installation, PrivateKey: gh.PEM, Owner: gh.Owner, Repo: gh.Repo, APIURL: gh.URL})
	if err != nil {
		t.Fatal(err)
	}
	cl := newCluster(
		remoteServer("utils", "utils", "utils_get_current_datetime", "utils_resolve_period", "utils_calculate"),
		remoteServer("loki", "loki", "loki_query_logs"),
		liveAgent("util-agent", 1, true, true),
		liveAgent("legacy", 1, true, false),
	)
	e := &env{t: t, db: d, gh: gh, git: git, cl: cl, clock: &clock{t: time.Now().UTC()}}
	e.admin, e.user = d.user(t, "root", true), d.user(t, "alice", false)
	e.who = e.user
	e.svc = New(Config{Git: git, Catalog: func() *catalog.Catalog { return cl.cat }, Pool: d.pool, PreviewKey: []byte("0123456789abcdef0123456789abcdef"),
		Logger: slog.New(slog.DiscardHandler), Now: e.clock.now,
		Identity: func(context.Context) (Identity, error) { return e.who, nil }})
	return e
}

func (e *env) as(id Identity) *env { e.who = id; return e }

func code(err error) connect.Code { return connect.CodeOf(err) }

func agentDef(name string, tools ...*harnessv1.ToolSelection) *harnessv1.AgentDefinition {
	return &harnessv1.AgentDefinition{Name: name, Kind: harnessv1.AgentKind_AGENT_KIND_AGENT, Description: "Reads logs for " + name, ModelId: "deepseek-v4.1-flash",
		Instructions: "Be careful with " + name + ".", Tools: tools}
}

func sel(server string, tools []string, approval ...string) *harnessv1.ToolSelection {
	return &harnessv1.ToolSelection{ServerId: server, ToolNames: tools, ApprovalToolNames: approval}
}

func spec(op harnessv1.ChangeOperation, def *harnessv1.AgentDefinition) *harnessv1.AgentChangeSpec {
	return &harnessv1.AgentChangeSpec{Operation: op, Definition: def}
}

const (
	opCreate = harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE
	opEdit   = harnessv1.ChangeOperation_CHANGE_OPERATION_EDIT
	opDelete = harnessv1.ChangeOperation_CHANGE_OPERATION_DELETE
)

func (e *env) preview(sp *harnessv1.AgentChangeSpec) (*harnessv1.PreviewAgentChangeResponse, error) {
	e.t.Helper()
	r, err := e.svc.PreviewAgentChange(context.Background(), connect.NewRequest(&harnessv1.PreviewAgentChangeRequest{Change: sp}))
	if err != nil {
		return nil, err
	}
	return r.Msg, nil
}

// open previews and opens in one step, as the form does.
func (e *env) open(sp *harnessv1.AgentChangeSpec) (*harnessv1.AgentChange, error) {
	e.t.Helper()
	p, err := e.preview(sp)
	if err != nil {
		return nil, err
	}
	r, err := e.svc.OpenAgentChange(context.Background(), connect.NewRequest(&harnessv1.OpenAgentChangeRequest{Change: sp, PreviewToken: p.PreviewToken}))
	if err != nil {
		return nil, err
	}
	return r.Msg.Change, nil
}

var (
	metaGet    = metav1.GetOptions{}
	metaCreate = metav1.CreateOptions{}
	metaUpdate = metav1.UpdateOptions{}
)

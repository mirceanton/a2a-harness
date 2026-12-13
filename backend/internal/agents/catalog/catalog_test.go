package catalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

// agent builds a Kagent Agent resource the way the cluster serves it.
func agent(ns, name string, gen, observed int64, ready bool, annotations map[string]any, tools ...any) *unstructured.Unstructured {
	status := "False"
	if ready {
		status = "True"
	}
	meta := map[string]any{"name": name, "namespace": ns, "generation": gen}
	if annotations != nil {
		meta["annotations"] = annotations
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "api.kagent.dev/v1alpha3", "kind": "Agent", "metadata": meta,
		"spec": map[string]any{"template": map[string]any{"inline": map[string]any{
			"description": "About " + name, "tools": tools}}},
		"status": map[string]any{"observedGeneration": observed, "conditions": []any{
			map[string]any{"type": "Accepted", "status": "True"},
			map[string]any{"type": "Ready", "status": status},
		}},
	}}
}

func mcp(server string, approval bool, tools ...any) map[string]any {
	return map[string]any{"mcp": map[string]any{"server": map[string]any{"kind": "RemoteMCPServer", "name": server}, "tools": tools, "requireApproval": approval}}
}

func fixtureAgents() []runtime.Object {
	return []runtime.Object{
		agent("ai-agents", "cluster-doctor", 2, 2, true, nil,
			mcp("flux", false, "flux_get_flux_instance", "flux_get_kubernetes_events"),
			mcp("utils", false, "utils_get_current_datetime"),
			mcp("utils", true, "utils_calculate")),
		agent("ai-agents", "coordinator", 1, 1, true,
			map[string]any{AnnotationTeamMembers: `[{"namespace":"ai-agents","name":"cluster-doctor"},{"name":"repo-engineer"}]`},
			mcp("controller", false, "invoke_agent", "get_task", "list_agents")),
		agent("ai-agents", "calc-team", 1, 1, true, nil,
			map[string]any{"subAgent": map[string]any{"name": "calculator", "templateRef": map[string]any{"name": "calc-tmpl"}}}),
		agent("ai-agents", "repo-engineer", 1, 1, true, map[string]any{AnnotationKind: "agent", AnnotationDisplayName: "Repo Engineer ✎"}),
		agent("ai-agents", "generic-chat", 1, 1, true, map[string]any{AnnotationHidden: "true"}),
		agent("ai-agents", "stale", 2, 1, true, nil), // Ready from an older generation: a PR change is still rolling out
		agent("ai-agents", "starting", 1, 0, false, nil),
		agent("ai-agents", "broken-card", 1, 1, true, nil),
		agent("elsewhere", "not-watched", 1, 1, true, nil),
	}
}

type cardServer struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hits map[string]int
	auth []string
}

// newCardServer serves cards the way Kagent does, except where a test breaks one.
func newCardServer(t *testing.T) (*cardServer, *a2a.Gateway) {
	cs := &cardServer{hits: map[string]int{}}
	cs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.mu.Lock()
		cs.hits[r.URL.Path]++
		cs.auth = append(cs.auth, r.Header.Get("Authorization"))
		cs.mu.Unlock()
		switch {
		case strings.Contains(r.URL.Path, "broken-card"):
			http.Error(w, "boom", http.StatusInternalServerError)
		case strings.Contains(r.URL.Path, "repo-engineer"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"name":"repo_engineer","description":"card","supportedInterfaces":[],"capabilities":{},"defaultInputModes":["text","image/png"],"defaultOutputModes":["text"],"skills":[],"version":"v1"}`)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"name":"x","description":"card","supportedInterfaces":[],"capabilities":{},"defaultInputModes":["text"],"defaultOutputModes":["text"],"skills":[],"version":"v1"}`)
		}
	}))
	t.Cleanup(cs.srv.Close)
	gw, err := a2a.NewGateway(cs.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return cs, gw
}

func (c *cardServer) count(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits["/agents/ai-agents/"+name+"/.well-known/agent-card.json"]
}

func newCatalog(t *testing.T, gw CardFetcher, cfg Config) *Catalog {
	t.Helper()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds(), fixtureAgents()...)
	if cfg.Namespaces == nil {
		cfg.Namespaces = []string{"ai-agents"}
	}
	return New(dyn, gw, cfg)
}

var token a2a.TokenSource = func(context.Context) (string, error) { return "user-token", nil }

func byName(entries []Entry) map[string]Entry {
	m := map[string]Entry{}
	for _, e := range entries {
		m[e.Name] = e
	}
	return m
}

func TestListJoinsResourcesAndCards(t *testing.T) {
	cs, gw := newCardServer(t)
	c := newCatalog(t, gw, Config{})
	entries, err := c.List(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	// Teams first, then agents, each by name; hidden and unwatched agents are absent.
	if got, want := strings.Join(names, ","), "calc-team,coordinator,broken-card,cluster-doctor,repo-engineer,stale,starting"; got != want {
		t.Fatalf("order = %s, want %s", got, want)
	}
	m := byName(entries)

	doctor := m["cluster-doctor"]
	if doctor.Kind != harnessv1.AgentKind_AGENT_KIND_AGENT || doctor.DisplayName != "Cluster Doctor" || doctor.Description != "About cluster-doctor" ||
		doctor.IconURL != "/api/agents/cluster-doctor/icon" || doctor.Status != StatusReady || !doctor.Ready {
		t.Fatalf("cluster-doctor = %+v", doctor)
	}
	if strings.Join(doctor.MCPServerIDs, ",") != "flux,utils" || strings.Join(doctor.Teams, ",") != "coordinator" {
		t.Fatalf("servers %v teams %v", doctor.MCPServerIDs, doctor.Teams)
	}
	// A server bound twice (S3: one binding per approval class) is one selection with all its tools.
	var utils []string
	for _, s := range doctor.Tools {
		if s.GetServerId() == "utils" {
			utils = s.GetToolNames()
		}
	}
	if strings.Join(utils, ",") != "utils_get_current_datetime,utils_calculate" || len(doctor.Tools) != 2 {
		t.Fatalf("tools = %v", doctor.Tools)
	}

	coord := m["coordinator"]
	if coord.Kind != harnessv1.AgentKind_AGENT_KIND_TEAM || strings.Join(coord.Members, ",") != "cluster-doctor,repo-engineer" || len(coord.Tools) != 0 {
		t.Fatalf("coordinator = %+v", coord)
	}
	if calc := m["calc-team"]; calc.Kind != harnessv1.AgentKind_AGENT_KIND_TEAM || strings.Join(calc.Members, ",") != "calculator" {
		t.Fatalf("subAgent team = %+v", calc)
	}
	if repo := m["repo-engineer"]; repo.DisplayName != "Repo Engineer ✎" || strings.Join(repo.AcceptedInput, ",") != "text,image/png" ||
		strings.Join(repo.Teams, ",") != "coordinator" {
		t.Fatalf("repo-engineer = %+v", repo)
	}
	if m["stale"].Status != StatusNotReady || m["stale"].Ready || m["starting"].Status != StatusNotReady {
		t.Fatalf("readiness: stale=%+v starting=%+v", m["stale"], m["starting"])
	}
	if broken := m["broken-card"]; broken.Status != StatusDegraded || !broken.Ready || broken.Description != "About broken-card" || strings.Join(broken.AcceptedInput, ",") != "text" {
		t.Fatalf("an unreachable agent must still be listed from its resource: %+v", broken)
	}
	// Not-ready agents are not probed, and every probe carried the caller's token.
	if cs.count("stale") != 0 || cs.count("starting") != 0 {
		t.Fatal("fetched cards of agents that are not ready")
	}
	for _, a := range cs.auth {
		if a != "Bearer user-token" {
			t.Fatalf("card fetched with %q", a)
		}
	}
}

func TestCardsAreCachedAndFailuresBackOff(t *testing.T) {
	cs, gw := newCardServer(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	c := newCatalog(t, gw, Config{CardTTL: time.Minute, ListTTL: time.Second, Now: func() time.Time { return now }})
	list := func() map[string]Entry {
		e, err := c.List(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		return byName(e)
	}
	list()
	now = now.Add(3 * time.Second)
	list()
	if cs.count("cluster-doctor") != 1 || cs.count("broken-card") != 1 {
		t.Fatalf("hits after two lists: doctor %d broken %d", cs.count("cluster-doctor"), cs.count("broken-card"))
	}
	now = now.Add(10 * time.Second) // past a failure's short memory (TTL/10) but inside the success TTL
	list()
	if cs.count("cluster-doctor") != 1 || cs.count("broken-card") != 2 {
		t.Fatalf("failed fetch not retried: doctor %d broken %d", cs.count("cluster-doctor"), cs.count("broken-card"))
	}
	now = now.Add(time.Minute)
	list()
	if cs.count("cluster-doctor") != 2 {
		t.Fatalf("stale card not refreshed: %d", cs.count("cluster-doctor"))
	}
}

func TestRefusalForOneCallerDoesNotDegradeTheAgentForOthers(t *testing.T) {
	var forbid sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, no := forbid.Load(r.Header.Get("Authorization")); no {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"name":"x","description":"d","supportedInterfaces":[],"capabilities":{},"defaultInputModes":["text"],"defaultOutputModes":["text"],"skills":[],"version":"v1"}`)
	}))
	defer srv.Close()
	gw, _ := a2a.NewGateway(srv.URL)
	c := newCatalog(t, gw, Config{})
	forbid.Store("Bearer mallory", true)
	as := func(tok string) map[string]Entry {
		e, err := c.List(context.Background(), func(context.Context) (string, error) { return tok, nil })
		if err != nil {
			t.Fatal(err)
		}
		return byName(e)
	}
	if as("mallory")["cluster-doctor"].Status != StatusDegraded {
		t.Fatal("a refused caller should see the agent degraded")
	}
	if as("alice")["cluster-doctor"].Status != StatusReady {
		t.Fatal("one caller's refusal leaked to another")
	}
}

func TestLookupResolvesWithoutProbing(t *testing.T) {
	cs, gw := newCardServer(t)
	c := newCatalog(t, gw, Config{})
	e, err := c.Lookup(context.Background(), "cluster-doctor")
	if err != nil || e.Ref != (a2a.AgentRef{Namespace: "ai-agents", Name: "cluster-doctor"}) || e.Kind != harnessv1.AgentKind_AGENT_KIND_AGENT {
		t.Fatalf("lookup = %+v, %v", e, err)
	}
	if _, err = c.Lookup(context.Background(), "generic-chat"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hidden agent: %v", err)
	}
	if _, err = c.Lookup(context.Background(), "not-watched"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unwatched namespace: %v", err)
	}
	if len(cs.hits) != 0 {
		t.Fatal("Lookup must not fetch cards")
	}
}

func TestHiddenByLabelAndMultipleNamespaces(t *testing.T) {
	labelled := agent("ai-agents", "labelled", 1, 1, true, nil)
	labelled.SetLabels(map[string]string{AnnotationHidden: "true"})
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds(),
		labelled, agent("ai-agents", "a", 1, 1, true, nil), agent("elsewhere", "b", 1, 1, true, nil))
	c := New(dyn, nil, Config{Namespaces: []string{"ai-agents", "elsewhere"}})
	entries, err := c.List(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "a" || entries[1].Name != "b" || entries[0].Status != StatusReady {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestListAgentsService(t *testing.T) {
	_, gw := newCardServer(t)
	c := newCatalog(t, gw, Config{})
	ctx := context.Background()
	svc := NewService(c, func(ctx context.Context) (string, error) {
		if ctx.Value(authKey{}) == nil {
			return "", errors.New("no session")
		}
		return "user-token", nil
	}, false)
	authed := context.WithValue(ctx, authKey{}, true)

	if _, err := svc.ListAgents(ctx, &harnessv1.ListAgentsRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("unauthenticated call: %v", err)
	}
	var got []string
	token := ""
	for pages := 0; ; pages++ {
		resp, err := svc.ListAgents(authed, &harnessv1.ListAgentsRequest{PageSize: 3, PageToken: token})
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range resp.Agents {
			got = append(got, a.GetName())
		}
		if token = resp.NextPageToken; token == "" {
			if pages != 2 {
				t.Fatalf("pages = %d", pages+1)
			}
			break
		}
	}
	if strings.Join(got, ",") != "calc-team,coordinator,broken-card,cluster-doctor,repo-engineer,stale,starting" {
		t.Fatalf("paged agents = %v", got)
	}
	if _, err := svc.ListAgents(authed, &harnessv1.ListAgentsRequest{PageToken: "-1"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad token: %v", err)
	}
	resp, err := svc.ListAgents(authed, &harnessv1.ListAgentsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	doctor := resp.Agents[3]
	if doctor.GetDisplayName() != "Cluster Doctor" || doctor.GetStatus() != StatusReady || len(doctor.GetTools()) != 2 || doctor.GetTeamNames()[0] != "coordinator" ||
		doctor.GetIconUrl() != "/api/agents/cluster-doctor/icon" || doctor.GetAcceptedInputTypes()[0] != "text" {
		t.Fatalf("proto = %v", doctor)
	}
	// Everything else stays for later tasks.
	if _, err = svc.ListModels(authed, &harnessv1.ListModelsRequest{}); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("ListModels: %v", err)
	}

	// Unconfigured authentication fails closed outside development.
	closed := NewService(c, nil, false)
	if _, err = closed.ListAgents(ctx, &harnessv1.ListAgentsRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("no auth configured: %v", err)
	}
	open := NewService(c, nil, true)
	resp, err = open.ListAgents(ctx, &harnessv1.ListAgentsRequest{})
	if err != nil || len(resp.Agents) != 7 {
		t.Fatalf("development listing: %v %v", resp, err)
	}
}

type authKey struct{}

// The handler options supplied through the module (the auth interceptor) wrap the service.
func TestHandlerOptionsApply(t *testing.T) {
	_, gw := newCardServer(t)
	c := newCatalog(t, gw, Config{})
	deny := func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			info, _ := connect.CallInfoForServerContext(ctx)
			if info.RequestHeader().Get("Authorization") == "" {
				return connect.NewError(connect.CodeUnauthenticated, "no credentials")
			}
			return next(ctx, spec, stream)
		}
	}
	h := server.ServiceHandler([]connect.ServerInterceptor{deny}, func(s *connect.Server) {
		harnessv1connect.RegisterAgentServiceHandler(s, NewService(c, nil, true))
	})
	mux := http.NewServeMux()
	mux.Handle("/", h)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := harnessv1connect.NewAgentServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL, connecthttp.WithReadMaxBytes(0))))

	if _, err := client.ListAgents(context.Background(), &harnessv1.ListAgentsRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("interceptor not applied: %v", err)
	}
	ctx, info := connect.NewClientContext(context.Background())
	info.RequestHeader().Set("Authorization", "Bearer x")
	resp, err := client.ListAgents(ctx, &harnessv1.ListAgentsRequest{})
	if err != nil || len(resp.Agents) != 7 {
		t.Fatalf("authorised call: %v %v", resp, err)
	}
}

func listKinds() map[schema.GroupVersionResource]string {
	return map[schema.GroupVersionResource]string{agentsGVR: "AgentList", mcpServersGVR: "RemoteMCPServerList", modelsGVR: "ModelConfigList"}
}

func remoteServer(ns, name, url string, passthrough bool) *unstructured.Unstructured {
	spec := map[string]any{"url": url, "protocol": "STREAMABLE_HTTP"}
	if passthrough {
		spec["tokenPassthrough"] = true
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "api.kagent.dev/v1alpha3", "kind": "RemoteMCPServer",
		"metadata": map[string]any{"name": name, "namespace": ns}, "spec": spec}}
}

func TestUserMCPServersFromPassthroughRemoteServers(t *testing.T) {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds(),
		// The RemoteMCPServer is called "firefly" in Kagent and "firefly-user" on the gateway (S7).
		remoteServer("ai-agents", "firefly", "https://mcp-gw.example/mcp/firefly-user", true),
		remoteServer("ai-agents", "utils", "https://mcp-gw.example/mcp/utils", true),
		remoteServer("ai-agents", "flux", "https://mcp-gw.example/mcp/flux", false),
		remoteServer("ai-agents", "controller", "http://kagent-controller.ai-system:8083/mcp", true),
		remoteServer("other", "elsewhere", "https://mcp-gw.example/mcp/elsewhere", true),
		agent("ai-agents", "firefly", 1, 1, true, nil,
			mcp("firefly", false, "firefly-user_get_summary"), mcp("firefly", true, "firefly-user_create_tag"), mcp("utils", false, "utils_calculate")),
		agent("ai-agents", "plain", 1, 1, true, nil, mcp("flux", false, "flux_get_flux_instance")),
		agent("ai-agents", "lead", 1, 1, true,
			map[string]any{AnnotationTeamMembers: `[{"name":"firefly"}]`}, mcp("controller", false, "invoke_agent")),
		agent("ai-agents", "crossns", 1, 1, true, nil,
			map[string]any{"mcp": map[string]any{"server": map[string]any{"kind": "RemoteMCPServer", "name": "elsewhere", "namespace": "other"}, "tools": []any{"x"}}}),
	)
	c := New(dyn, nil, Config{Namespaces: []string{"ai-agents", "other"}})
	entries, err := c.List(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, e := range entries {
		got[e.Name] = e.UserMCPServers
	}
	want := map[string][]string{
		"firefly": {"firefly-user", "utils"}, // utils is passthrough too; the pre-flight ignores servers no app serves
		"plain":   nil,
		"lead":    {"firefly-user", "utils"}, // a team needs its members' servers
		"crossns": {"elsewhere"},
	}
	for name, w := range want {
		if fmt.Sprint(got[name]) != fmt.Sprint(w) {
			t.Errorf("%s: UserMCPServers = %v, want %v", name, got[name], w)
		}
	}
}

func TestRemoteMCPServerListFailureDoesNotBreakTheCatalog(t *testing.T) {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds(),
		agent("ai-agents", "firefly", 1, 1, true, nil, mcp("firefly", false, "t")))
	dyn.PrependReactor("list", "remotemcpservers", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("forbidden")
	})
	c := New(dyn, nil, Config{})
	e, err := c.Lookup(context.Background(), "firefly")
	if err != nil || len(e.UserMCPServers) != 0 || !e.Ready {
		t.Fatalf("entry = %+v, err = %v", e, err)
	}
}

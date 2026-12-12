package agents

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/gitops/render"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgotesting "k8s.io/client-go/testing"
)

func hasMessage(msgs []*harnessv1.ValidationMessage, severity, contains string) bool {
	for _, m := range msgs {
		if m.GetSeverity() == severity && strings.Contains(m.GetMessage(), contains) {
			return true
		}
	}
	return false
}

func TestPreviewRendersTheBundleAndTheAggregatorAndChecksIt(t *testing.T) {
	e := newEnv(t)
	def := agentDef("log-reader", sel("loki", []string{"loki_query_logs"}), sel("utils", []string{"utils_get_current_datetime", "utils_calculate"}, "utils_calculate"))
	def.IconUrl = "https://icons.example/log.png"
	def.CredentialReferences = []string{"jellyfin-api-key"}
	p, err := e.preview(spec(opCreate, def))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range p.Files {
		files[f.Path] = f.Yaml
	}
	for _, want := range []string{"agents/log-reader/kustomization.yaml", "agents/log-reader/agent.yaml",
		"agents/log-reader/identity.yaml", "agents/log-reader/prompt.configmap.yaml", "agents/kustomization.yaml"} {
		if files[want] == "" {
			t.Errorf("missing %s; files = %v", want, keysOf(files))
		}
	}
	agentYAML := files["agents/log-reader/agent.yaml"]
	for _, want := range []string{"harness.mirceanton.com/icon-url: https://icons.example/log.png", "requireApproval: true", "utils_calculate", "loki_query_logs",
		"harness.mirceanton.com/credential-ref: jellyfin-api-key"} {
		if !strings.Contains(agentYAML, want) {
			t.Errorf("agent.yaml lacks %q", want)
		}
	}
	// The aggregator keeps its comment and gains one sorted line.
	agg := files["agents/kustomization.yaml"]
	if !strings.Contains(agg, "# managed by hand and by the app") || !strings.Contains(agg, "- ./log-reader") || strings.Index(agg, "./legacy") > strings.Index(agg, "./log-reader") || strings.Index(agg, "./log-reader") > strings.Index(agg, "./util-agent") {
		t.Errorf("aggregator = %q", agg)
	}
	for _, m := range p.Messages {
		if m.Severity == "ERROR" {
			t.Errorf("unexpected error: %v", m)
		}
	}
	if p.PreviewToken == "" || len(p.DeletedPaths) != 0 {
		t.Fatalf("token = %q, deleted = %v", p.PreviewToken, p.DeletedPaths)
	}
	if e.gh.Writes() != 0 {
		t.Fatal("a preview must not write to GitHub")
	}
}

func keysOf(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestPreviewReportsCheckerFindings(t *testing.T) {
	e := newEnv(t)
	p, err := e.preview(spec(opCreate, agentDef("bad", sel("not-a-server", []string{"x"}))))
	if err != nil {
		t.Fatal(err)
	}
	if !hasMessage(p.Messages, "ERROR", "not in the owner catalog") {
		t.Fatalf("messages = %v", p.Messages)
	}
	// An unknown tool on a known server is only a warning (the catalog may lag).
	p, _ = e.preview(spec(opCreate, agentDef("ok", sel("utils", []string{"utils_calculate", "utils_made_up"}))))
	if !hasMessage(p.Messages, "WARN", "utils_made_up") || hasMessage(p.Messages, "ERROR", "") {
		t.Fatalf("messages = %v", p.Messages)
	}
	// A missing credential secret is an error.
	d := agentDef("cred")
	d.CredentialReferences = []string{"no-such-secret"}
	p, _ = e.preview(spec(opCreate, d))
	if !hasMessage(p.Messages, "ERROR", "no-such-secret") {
		t.Fatalf("messages = %v", p.Messages)
	}
}

func TestOpenRefusesAChangeWithErrorsOrABadToken(t *testing.T) {
	e := newEnv(t)
	bad := spec(opCreate, agentDef("bad", sel("not-a-server", []string{"x"})))
	if _, err := e.open(bad); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "validation errors") {
		t.Fatalf("errors: %v", err)
	}
	good := spec(opCreate, agentDef("fine"))
	p, err := e.preview(good)
	if err != nil {
		t.Fatal(err)
	}
	open := func(token string, sp *harnessv1.AgentChangeSpec) error {
		_, err := e.svc.OpenAgentChange(context.Background(), connect.NewRequest(&harnessv1.OpenAgentChangeRequest{Change: sp, PreviewToken: token}))
		return err
	}
	if err := open("", good); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("no token: %v", err)
	}
	changed := spec(opCreate, agentDef("fine"))
	changed.Definition.Instructions = "something nobody previewed"
	if err := open(p.PreviewToken, changed); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("token for another spec: %v", err)
	}
	e.as(e.admin)
	if err := open(p.PreviewToken, good); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("token of another user: %v", err)
	}
	e.as(e.user)
	e.clock.advance(previewTTL + time.Minute)
	if err := open(p.PreviewToken, good); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("expired token: %v", err)
	}
	if e.gh.Writes() != 0 {
		t.Fatalf("a refused open wrote to GitHub (%d writes)", e.gh.Writes())
	}
}

func TestOpenCreatesTheBranchCommitPRAndRecordsTheRequester(t *testing.T) {
	e := newEnv(t)
	ch, err := e.open(spec(opCreate, agentDef("log-reader", sel("loki", []string{"loki_query_logs"}))))
	if err != nil {
		t.Fatal(err)
	}
	if ch.State != "pr_open" || ch.PrNumber != 1 || ch.AgentName != "log-reader" || ch.RequestedBy != "alice" || ch.Operation != opCreate ||
		!strings.HasPrefix(ch.Branch, "harness/agent/log-reader-") || ch.PrUrl == "" {
		t.Fatalf("change = %v", ch)
	}
	files := e.gh.BranchFiles(ch.Branch)
	if files["agents/log-reader/agent.yaml"] == "" || !strings.Contains(files["agents/kustomization.yaml"], "./log-reader") {
		t.Fatalf("branch files: %v", keysOf(files))
	}
	if files["agents/legacy/agent.yaml"] == "" || files["secrets/api-key.sops.yaml"] == "" {
		t.Fatal("the commit must keep every other file")
	}
	for path := range files {
		if !strings.HasPrefix(path, "agents/") && !strings.HasPrefix(path, "secrets/") {
			t.Errorf("unexpected path %s", path)
		}
	}
	pr := e.gh.PR(1)
	if pr.Base != "main" || pr.Head != ch.Branch || !strings.Contains(pr.Title, "log-reader") {
		t.Fatalf("pr = %+v", pr)
	}
	for _, want := range []string{"alice", "agents/log-reader/agent.yaml", "```yaml"} {
		if !strings.Contains(pr.Body, want) {
			t.Errorf("PR body lacks %q", want)
		}
	}
	if strings.Join(pr.Labels, ",") != "harness,harness/agent,harness/create" {
		t.Errorf("labels = %v", pr.Labels)
	}
	// The base branch is untouched until the PR is merged.
	if _, ok := e.gh.Files["agents/log-reader/agent.yaml"]; ok {
		t.Fatal("the base branch changed before the merge")
	}
	got, err := e.svc.GetAgentChange(context.Background(), connect.NewRequest(&harnessv1.GetAgentChangeRequest{ChangeId: ch.Id}))
	if err != nil || got.Msg.Change.PrNumber != 1 {
		t.Fatalf("get = %v, %v", got, err)
	}
	// A second change for the same name is refused while the first is open.
	if _, err := e.open(spec(opCreate, agentDef("log-reader"))); code(err) != connect.CodeAlreadyExists {
		t.Fatalf("second open: %v", err)
	}
}

func TestListShowsAnAgentThatExistsOnlyAsAnOpenPR(t *testing.T) {
	e := newEnv(t)
	ch, err := e.open(spec(opCreate, agentDef("log-reader", sel("loki", []string{"loki_query_logs"}))))
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := e.cl.cat.List(context.Background(), nil)
	var list []*harnessv1.Agent
	for _, en := range entries {
		list = append(list, en.Proto())
	}
	out, err := e.svc.Overlay(context.Background(), list)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*harnessv1.Agent{}
	for _, a := range out {
		byName[a.Name] = a
	}
	pending := byName["log-reader"]
	if pending == nil || pending.Status != "pr_open" || pending.Change.GetId() != ch.Id || pending.Kind != harnessv1.AgentKind_AGENT_KIND_AGENT || pending.Description == "" || pending.DisplayName != "Log Reader" {
		t.Fatalf("pending = %v", pending)
	}
	if byName["util-agent"].Change != nil || !byName["util-agent"].AppManaged || byName["legacy"].AppManaged {
		t.Fatalf("live agents: %v %v", byName["util-agent"], byName["legacy"])
	}
}

func TestEditAndDeleteAreAdminOnlyAndOnlyForAgentsTheAppCreated(t *testing.T) {
	e := newEnv(t)
	edit := spec(opEdit, agentDef("util-agent", sel("utils", []string{"utils_calculate"})))
	del := spec(opDelete, &harnessv1.AgentDefinition{Name: "util-agent", Kind: harnessv1.AgentKind_AGENT_KIND_AGENT})
	for name, sp := range map[string]*harnessv1.AgentChangeSpec{"edit": edit, "delete": del} {
		if _, err := e.preview(sp); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s by a user: %v", name, err)
		}
	}
	e.as(e.admin)
	if _, err := e.preview(spec(opEdit, agentDef("legacy"))); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "not created by the app") {
		t.Errorf("hand-written agent: %v", err)
	}
	if _, err := e.preview(spec(opEdit, agentDef("ghost"))); code(err) != connect.CodeNotFound {
		t.Errorf("missing agent: %v", err)
	}
	if _, err := e.preview(spec(opCreate, agentDef("util-agent"))); code(err) != connect.CodeAlreadyExists {
		t.Errorf("duplicate name: %v", err)
	}
	// A name that exists only in the cluster counts too.
	e.cl.put(t, liveAgent("cluster-only", 1, true, false))
	if _, err := e.preview(spec(opCreate, agentDef("cluster-only"))); code(err) != connect.CodeAlreadyExists {
		t.Errorf("cluster-only name: %v", err)
	}
	e.as(e.user)
	// Creating is open to everyone.
	if _, err := e.open(spec(opCreate, agentDef("another"))); err != nil {
		t.Errorf("create by a user: %v", err)
	}
}

func TestEditReplacesTheFilesOfTheDirectory(t *testing.T) {
	e := newEnv(t)
	e.as(e.admin)
	// Edit: drop the approval-gated tool and the credential, change the prompt.
	def := agentDef("util-agent", sel("utils", []string{"utils_get_current_datetime"}))
	def.Description = "Clock only"
	ch, err := e.open(spec(opEdit, def))
	if err != nil {
		t.Fatal(err)
	}
	if ch.Operation != opEdit || ch.State != "pr_open" || ch.RequestedBy != "root" {
		t.Fatalf("change = %v", ch)
	}
	files := e.gh.BranchFiles(ch.Branch)
	if !strings.Contains(files["agents/util-agent/agent.yaml"], "Clock only") || strings.Contains(files["agents/util-agent/agent.yaml"], "utils_calculate") {
		t.Fatalf("agent.yaml was not updated:\n%s", files["agents/util-agent/agent.yaml"])
	}
	// An edit leaves the aggregator alone and keeps the other agents.
	if files["agents/kustomization.yaml"] != e.gh.Files["agents/kustomization.yaml"] || files["agents/legacy/agent.yaml"] == "" {
		t.Fatal("an edit changed files outside the agent's directory")
	}
	if !strings.Contains(e.gh.PR(1).Title, "update agent util-agent") {
		t.Errorf("title = %q", e.gh.PR(1).Title)
	}
}

func TestDeleteRemovesTheDirectoryAndTheAggregatorLineAndExplainsPruning(t *testing.T) {
	e := newEnv(t)
	e.as(e.admin)
	sp := spec(opDelete, &harnessv1.AgentDefinition{Name: "util-agent", Kind: harnessv1.AgentKind_AGENT_KIND_AGENT})
	p, err := e.preview(sp)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.DeletedPaths) < 5 || len(p.Files) != 1 || p.Files[0].Path != "agents/kustomization.yaml" || strings.Contains(p.Files[0].Yaml, "util-agent") {
		t.Fatalf("preview: deleted = %v, files = %v", p.DeletedPaths, p.Files)
	}
	ch, err := e.open(sp)
	if err != nil {
		t.Fatal(err)
	}
	files := e.gh.BranchFiles(ch.Branch)
	for path := range files {
		if strings.HasPrefix(path, "agents/util-agent/") {
			t.Errorf("%s survived the delete", path)
		}
	}
	if files["agents/legacy/agent.yaml"] == "" || !strings.Contains(files["agents/kustomization.yaml"], "./legacy") || strings.Contains(files["agents/kustomization.yaml"], "util-agent") {
		t.Fatalf("aggregator or neighbours wrong: %q", files["agents/kustomization.yaml"])
	}
	body := e.gh.PR(1).Body
	if !strings.Contains(body, "prune: disabled") || !strings.Contains(body, "single Flux Kustomization") || !strings.Contains(body, "Flux **prunes** them") || !strings.Contains(body, "leaves them in the cluster") {
		t.Errorf("the PR body must explain the prune semantics:\n%s", body)
	}
}

func TestAnAgentUsedByATeamCannotBeDeleted(t *testing.T) {
	e := newEnv(t)
	team := &harnessv1.AgentDefinition{Name: "ops-team", Kind: harnessv1.AgentKind_AGENT_KIND_TEAM, Description: "Ops", ModelId: "deepseek-v4.1-flash",
		MemberNames: []string{"util-agent"}, TeamStrategy: harnessv1.TeamStrategy_TEAM_STRATEGY_SEQUENTIAL}
	ch, err := e.open(spec(opCreate, team))
	if err != nil {
		t.Fatal(err)
	}
	files := e.gh.BranchFiles(ch.Branch)
	members := files["teams/ops-team/members.yaml"]
	if members == "" || !strings.Contains(members, "Use the utils tools.") || !strings.Contains(members, "utils_get_current_datetime") ||
		!strings.Contains(files["teams/kustomization.yaml"], "./ops-team") {
		t.Fatalf("team files: %v", keysOf(files))
	}
	e.gh.Merge(1)
	e.as(e.admin)
	if _, err := e.preview(spec(opDelete, &harnessv1.AgentDefinition{Name: "util-agent", Kind: harnessv1.AgentKind_AGENT_KIND_AGENT})); code(err) != connect.CodeFailedPrecondition ||
		!strings.Contains(err.Error(), "ops-team") {
		t.Fatalf("delete of a member: %v", err)
	}
	// A team cannot contain a team or a missing agent.
	e.as(e.user)
	bad := &harnessv1.AgentDefinition{Name: "meta", Kind: harnessv1.AgentKind_AGENT_KIND_TEAM, Description: "x", MemberNames: []string{"ops-team"}}
	if _, err := e.preview(spec(opCreate, bad)); code(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "teams never contain teams") {
		t.Errorf("team in team: %v", err)
	}
	bad.MemberNames = []string{"nobody"}
	if _, err := e.preview(spec(opCreate, bad)); code(err) != connect.CodeInvalidArgument {
		t.Errorf("missing member: %v", err)
	}
}

func TestEveryWrittenPathStaysInsideAgentsAndTeams(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{"../.github", "a/../../x", ".github", "x/y", "Upper", ""} {
		if _, err := e.preview(spec(opCreate, agentDef(name))); code(err) != connect.CodeInvalidArgument {
			t.Errorf("name %q: %v", name, err)
		}
	}
	if e.gh.Writes() != 0 {
		t.Fatal("a refused name reached GitHub")
	}
}

func TestChangesNeedGitOpsToBeConfigured(t *testing.T) {
	e := newEnv(t)
	off := New(Config{Catalog: func() *catalog.Catalog { return e.cl.cat }, Pool: e.db.pool, PreviewKey: []byte("0123456789abcdef"), Identity: func(context.Context) (Identity, error) { return e.user, nil }})
	if _, err := off.PreviewAgentChange(context.Background(), connect.NewRequest(&harnessv1.PreviewAgentChangeRequest{Change: spec(opCreate, agentDef("x"))})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("preview: %v", err)
	}
	if _, err := off.Overlay(context.Background(), nil); err != nil {
		t.Fatalf("listing must keep working: %v", err)
	}
}

func TestDefinitionRoundTripsThroughGit(t *testing.T) {
	e := newEnv(t)
	got, err := e.svc.GetAgentDefinition(context.Background(), connect.NewRequest(&harnessv1.GetAgentDefinitionRequest{Name: "util-agent"}))
	if err != nil {
		t.Fatal(err)
	}
	d := got.Msg.Definition
	if !got.Msg.AppManaged || d.Kind != harnessv1.AgentKind_AGENT_KIND_AGENT || d.Description != "Clock and calculator" || d.Instructions != "Use the utils tools." ||
		d.ModelId != "deepseek-v4.1-flash" || d.IconUrl != "https://icons.example/u.png" || len(d.Tools) != 1 || d.Tools[0].ServerId != "utils" ||
		strings.Join(d.Tools[0].ApprovalToolNames, ",") != "utils_calculate" || len(d.Tools[0].ToolNames) != 2 {
		t.Fatalf("definition = %v", d)
	}
	// Feeding it back as an edit renders the same files: nothing is lost.
	e.as(e.admin)
	p, err := e.preview(spec(opEdit, d))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Files) < 6 || len(p.DeletedPaths) != 0 {
		t.Fatalf("an unchanged edit must re-render the whole bundle and delete nothing: files = %d, deleted = %v", len(p.Files), p.DeletedPaths)
	}
	for _, f := range p.Files {
		if old := e.gh.Files[f.Path]; old != f.Yaml {
			t.Errorf("%s changes on an unchanged edit", f.Path)
		}
	}
	legacy, err := e.svc.GetAgentDefinition(context.Background(), connect.NewRequest(&harnessv1.GetAgentDefinitionRequest{Name: "legacy"}))
	if err != nil || legacy.Msg.AppManaged {
		t.Fatalf("legacy = %v, %v", legacy, err)
	}
	if _, err := e.svc.GetAgentDefinition(context.Background(), connect.NewRequest(&harnessv1.GetAgentDefinitionRequest{Name: "nope"})); code(err) != connect.CodeNotFound {
		t.Fatalf("missing: %v", err)
	}
}

func TestMcpCatalogAndCredentialReferences(t *testing.T) {
	e := newEnv(t)
	// firefly-user has discovery disabled: its tools come from the agents that bind it.
	fire := remoteServer("firefly", "firefly-user")
	if _, err := e.cl.dyn.Resource(gvrRemote).Namespace("ai-agents").Create(context.Background(), fire, metaCreate); err != nil {
		t.Fatal(err)
	}
	bound := liveAgent("firefly-agent", 1, true, false)
	if err := unstructured.SetNestedSlice(bound.Object, []any{map[string]any{"mcp": map[string]any{
		"server": map[string]any{"kind": "RemoteMCPServer", "name": "firefly"}, "tools": []any{"firefly-user_get_summary"}}}}, "spec", "template", "inline", "tools"); err != nil {
		t.Fatal(err)
	}
	e.cl.put(t, bound)
	servers, err := e.svc.McpCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*harnessv1.McpServer{}
	for _, s := range servers {
		byID[s.Id] = s
	}
	if len(byID["utils"].Tools) != 3 || byID["utils"].Tools[0].Description != "does utils_calculate" || byID["utils"].Description != "utils server" {
		t.Fatalf("utils = %v", byID["utils"])
	}
	if f := byID["firefly-user"]; f == nil || len(f.Tools) != 1 || f.Tools[0].Name != "firefly-user_get_summary" {
		t.Fatalf("firefly-user = %v", byID["firefly-user"])
	}
	refs, err := e.svc.ListCredentialReferences(context.Background(), connect.NewRequest(&harnessv1.ListCredentialReferencesRequest{}))
	if err != nil || strings.Join(refs.Msg.References, ",") != "jellyfin-api-key" {
		t.Fatalf("references = %v, %v", refs, err)
	}
}

func TestModelMustBeInTheAllowlist(t *testing.T) {
	e := newEnv(t)
	e.svc.models = func(context.Context) []*harnessv1.Model {
		return []*harnessv1.Model{{Id: "deepseek-v4.1-flash"}, {Id: "qwen3-32b"}}
	}
	// A model outside the list would map a model.<id> Keycloak role the user was never offered.
	d := agentDef("rogue-model")
	d.ModelId = "opus"
	if _, err := e.preview(spec(opCreate, d)); code(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "allowlist") {
		t.Fatalf("rogue model: %v", err)
	}
	// An empty allowlist refuses explicit models too (fail closed); the empty default still passes.
	e.svc.models = func(context.Context) []*harnessv1.Model { return nil }
	if _, err := e.preview(spec(opCreate, d)); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("no models configured: %v", err)
	}
	d.ModelId = ""
	if _, err := e.preview(spec(opCreate, d)); err != nil {
		t.Fatalf("default model: %v", err)
	}
	e.svc.models = func(context.Context) []*harnessv1.Model { return []*harnessv1.Model{{Id: "qwen3-32b"}} }
	d.ModelId = "qwen3-32b"
	if _, err := e.preview(spec(opCreate, d)); err != nil {
		t.Fatalf("listed model: %v", err)
	}
	if e.gh.Writes() != 0 {
		t.Fatal("a preview wrote to GitHub")
	}
}

func TestCatalogUnavailableFailsClosed(t *testing.T) {
	e := newEnv(t)
	e.cl.dyn.PrependReactor("list", "remotemcpservers", func(clientgotesting.Action) (bool, runtime.Object, error) {
		return true, nil, fmt.Errorf("apiserver down")
	})
	// Without the catalog the server/tool references cannot be checked, so the change is refused, not waved through.
	if _, err := e.preview(spec(opCreate, agentDef("cat-down"))); code(err) != connect.CodeUnavailable {
		t.Fatalf("preview with the catalog down: %v", err)
	}
	if e.gh.Writes() != 0 {
		t.Fatal("a refused preview wrote to GitHub")
	}
}

func TestYamlInjectionIsRefusedBeforeAnyWrite(t *testing.T) {
	e := newEnv(t)
	d := agentDef("inject-model")
	d.ModelId = "flash\n---\nkind: ClusterRoleBinding"
	if _, err := e.preview(spec(opCreate, d)); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("model injection: %v", err)
	}
	d = agentDef("inject-tool", sel("utils", []string{"x\n---\nkind: Secret"}))
	if _, err := e.preview(spec(opCreate, d)); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("tool injection: %v", err)
	}
	if e.gh.Writes() != 0 {
		t.Fatal("an injection attempt reached GitHub")
	}
}

func TestAggregatorEditing(t *testing.T) {
	base := "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  # note\n  - ./b\n  - ./d  # trailing\n"
	cases := []struct {
		name, in, agent string
		add             bool
		want            string
	}{
		{"insert first", base, "a", true, "resources:\n  # note\n  - ./a\n  - ./b\n  - ./d  # trailing\n"},
		{"insert middle", base, "c", true, "  - ./b\n  - ./c\n  - ./d"},
		{"insert last", base, "z", true, "  - ./d  # trailing\n  - ./z\n"},
		{"already listed", base, "b", true, base},
		{"remove", base, "b", false, "resources:\n  # note\n  - ./d  # trailing\n"},
		{"remove missing", base, "q", false, base},
		{"create file", "", "a", true, "resources:\n  - ./a\n"},
		{"remove from nothing", "", "a", false, ""},
	}
	for _, c := range cases {
		got := string(updateAggregator([]byte(c.in), c.agent, c.add))
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: got\n%s\nwant to contain\n%s", c.name, got, c.want)
		}
	}
}

func TestEditMigratesAnOldPerAgentLayoutToTheFlatOne(t *testing.T) {
	e := newEnv(t)
	// A bundle the old templates produced: app/ subdirectory, app.ks.yaml and a top kustomization applying it.
	old, err := render.Agent(render.AgentInput{Name: "old-layout", Description: "Old layout", Instructions: "Old."}, render.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range old {
		if p != "kustomization.yaml" {
			e.gh.Files["agents/old-layout/app/"+p] = string(b)
		}
	}
	e.gh.Files["agents/old-layout/app.ks.yaml"] = "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata:\n  name: kagent-old-layout\n"
	e.gh.Files["agents/old-layout/kustomization.yaml"] = "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - ./app.ks.yaml\n"
	e.gh.Files["agents/kustomization.yaml"] = e.gh.Files["agents/kustomization.yaml"] + "  - ./old-layout\n"
	e.as(e.admin)
	p, err := e.preview(spec(opEdit, agentDef("old-layout")))
	if err != nil {
		t.Fatal(err)
	}
	deleted := strings.Join(p.DeletedPaths, ",")
	if !strings.Contains(deleted, "agents/old-layout/app.ks.yaml") || !strings.Contains(deleted, "agents/old-layout/app/agent.yaml") {
		t.Fatalf("the old files must go: %v", p.DeletedPaths)
	}
	written := map[string]bool{}
	for _, f := range p.Files {
		written[f.Path] = true
	}
	if !written["agents/old-layout/agent.yaml"] || !written["agents/old-layout/kustomization.yaml"] || written["agents/old-layout/app.ks.yaml"] {
		t.Fatalf("files = %v", written)
	}
	for _, m := range p.Messages {
		if m.Severity == "ERROR" {
			t.Fatalf("the migrated layout must pass the checks: %v", m)
		}
	}
}

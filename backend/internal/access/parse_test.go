package access

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func parseTestdata(t *testing.T, roots ...string) *snapshot {
	t.Helper()
	objs := loadTestdata(t, roots...)
	snap, err := parseObjects(&Objects{
		Policies: filterKind(objs, "AgentgatewayPolicy"),
		Backends: filterKind(objs, "AgentgatewayBackend"),
		Models:   filterKind(objs, "AgentgatewayModel"),
		Routes:   filterKind(objs, "HTTPRoute"),
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return snap
}

func filterKind(objs []unstructured.Unstructured, kind string) []unstructured.Unstructured {
	var out []unstructured.Unstructured
	for _, o := range objs {
		if o.GetKind() == kind {
			out = append(out, o)
		}
	}
	return out
}

func TestParseReferenceShapes(t *testing.T) {
	snap := parseTestdata(t, "testdata/agentgateway", "testdata/extra")
	if !snap.a2aFound {
		t.Fatal("A2A route not detected")
	}
	if len(snap.a2aRules.allow) == 0 || snap.a2aRules.err != "" {
		t.Fatalf("A2A authz rules = %+v", snap.a2aRules)
	}
	// Models: example + deepseek + broken; speech backend is not a model.
	if len(snap.models) != 3 {
		t.Fatalf("models = %d, want 3", len(snap.models))
	}
	// MCP: example-agent, example-user, broken, locked. The speech (AI)
	// backend and the Gateway-targeted jwt policy contribute nothing.
	if len(snap.mcps) != 4 {
		t.Fatalf("mcps = %d, want 4", len(snap.mcps))
	}
	byTarget := map[string]mcpItem{}
	for _, m := range snap.mcps {
		byTarget[m.target] = m
	}
	if byTarget["example-agent"].credentialMode != "agent" {
		t.Errorf("example-agent mode = %q", byTarget["example-agent"].credentialMode)
	}
	if byTarget["example-user"].credentialMode != "user" {
		t.Errorf("example-user mode = %q", byTarget["example-user"].credentialMode)
	}
	if byTarget["broken"].rules.err == "" {
		t.Error("broken CEL must mark the item unknown")
	}
	if len(byTarget["locked"].rules.allow) == 0 || len(byTarget["locked"].rules.deny) == 0 {
		t.Error("Allow and Deny policies on one backend must merge")
	}
	// The user-mode route's agents-only guard is dropped, the server's own
	// role rule stays.
	if len(byTarget["example-user"].rules.allow) != 1 || byTarget["example-user"].rules.allow[0].refsAct {
		t.Errorf("example-user rules = %+v", byTarget["example-user"].rules)
	}
	for _, m := range snap.models {
		if m.name == "broken-model" && m.rules.err == "" {
			t.Error("malformed authorization shape must mark the model unknown")
		}
	}
}

// TestGitopsRoleConventions ties the T27 gitops role mappings to the gateway
// policies: the roles the templates assign are exactly the ones the CEL rules
// check (model.<name> on client agentgateway, mcp.<server> as a realm role).
func TestGitopsRoleConventions(t *testing.T) {
	f, err := os.Open("testdata/gitops/identity.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	roles := map[string]string{} // mapping name -> role name
	clientIDs := map[string]string{}
	dec := yaml.NewDecoder(f)
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			if err == io.EOF {
				break
			}
			t.Fatal(err)
		}
		if doc["kind"] != "KeycloakRoleMapping" {
			continue
		}
		spec, _ := doc["spec"].(map[string]any)
		role, _ := spec["role"].(map[string]any)
		name, _ := role["name"].(string)
		meta, _ := doc["metadata"].(map[string]any)
		mname, _ := meta["name"].(string)
		roles[mname] = name
		if cid, ok := role["clientId"].(string); ok {
			clientIDs[mname] = cid
		}
	}
	if roles["kagent-media-agent-model"] != "model.deepseek-v4.1-flash" || clientIDs["kagent-media-agent-model"] != "agentgateway" {
		t.Fatalf("model role mapping = %q clientId %q", roles["kagent-media-agent-model"], clientIDs["kagent-media-agent-model"])
	}
	if roles["kagent-media-agent-mcp-utils"] != "mcp.utils" || clientIDs["kagent-media-agent-mcp-utils"] != "" {
		t.Fatalf("mcp role mapping = %q, want realm role mcp.utils", roles["kagent-media-agent-mcp-utils"])
	}

	// The model role from the gitops bundle grants the deepseek model under
	// the reference model policy; the mcp.<server> convention grants a server.
	svc := newTestService(t, []string{roles["kagent-media-agent-model"], "mcp.example-agent"})
	entries := listAll(t, svc)
	wantGranted(t, entries, kindModel+"deepseek-v4.1-flash", "model.deepseek-v4.1-flash")
	wantGranted(t, entries, kindMCP+"example-agent", "mcp.example-agent")
}

func TestReadiness(t *testing.T) {
	reader := &countingReader{inner: testReader(t)}
	svc, err := NewService(reader, identityFor(nil), WithCacheTTL(0))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Readiness(context.Background()); err != nil {
		t.Fatalf("readiness: %v", err)
	}
	cold := &countingReader{inner: testReader(t)}
	cold.fail.Store(true)
	svc2, err := NewService(cold, identityFor(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc2.Readiness(context.Background()); err == nil {
		t.Fatal("cold readiness must fail when the cluster is unreachable")
	}
}

func TestAgentNamespaceDefault(t *testing.T) {
	svc := newTestService(t, []string{"agent.ai-agents.streamarr"})
	resp, err := svc.ListAccess(context.Background(), &harnessv1.ListAccessRequest{Kind: harnessv1.AccessKind_ACCESS_KIND_AGENT})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.GetEntries()) != 1 || resp.GetEntries()[0].GetId() != "streamarr" {
		t.Fatalf("entries = %+v", resp.GetEntries())
	}
	e := resp.GetEntries()[0]
	if e.GetAgent().GetName() != "streamarr" || !strings.Contains(e.GetGrantingRoles()[0], "streamarr") {
		t.Fatalf("minimal agent display / granting role wrong: %+v", e)
	}
}

package access

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

const (
	kindModel = "ACCESS_KIND_MODEL/"
	kindMCP   = "ACCESS_KIND_MCP_SERVER/"
	kindAgent = "ACCESS_KIND_AGENT/"
)

func newTestService(t *testing.T, roles []string, opts ...Option) *Service {
	t.Helper()
	all := append([]Option{WithAgentLister(testCatalog())}, opts...)
	svc, err := NewService(testReader(t), identityFor(roles), all...)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return svc
}

func listAll(t *testing.T, svc *Service) map[string]*harnessv1.AccessEntry {
	t.Helper()
	resp, err := svc.ListAccess(context.Background(), &harnessv1.ListAccessRequest{})
	if err != nil {
		t.Fatalf("ListAccess: %v", err)
	}
	return entryIndex(resp.Entries)
}

func wantGranted(t *testing.T, entries map[string]*harnessv1.AccessEntry, key string, granting ...string) {
	t.Helper()
	e, ok := entries[key]
	if !ok {
		t.Fatalf("%s: want granted, missing from response", key)
	}
	if e.GetUnknownReason() != "" {
		t.Fatalf("%s: unexpected unknown reason %q", key, e.GetUnknownReason())
	}
	if len(e.GetGrantingRoles()) != len(granting) {
		t.Fatalf("%s: granting roles = %v, want %v", key, e.GetGrantingRoles(), granting)
	}
	for i, r := range granting {
		if e.GetGrantingRoles()[i] != r {
			t.Fatalf("%s: granting roles = %v, want %v", key, e.GetGrantingRoles(), granting)
		}
	}
}

func wantAbsent(t *testing.T, entries map[string]*harnessv1.AccessEntry, key string) {
	t.Helper()
	if e, ok := entries[key]; ok {
		t.Fatalf("%s: want denied (absent), got entry %+v", key, e)
	}
}

func wantUnknown(t *testing.T, entries map[string]*harnessv1.AccessEntry, key string) {
	t.Helper()
	e, ok := entries[key]
	if !ok {
		t.Fatalf("%s: want shown as unknown, missing from response", key)
	}
	if e.GetUnknownReason() == "" {
		t.Fatalf("%s: want an unknown reason, got none", key)
	}
	if len(e.GetGrantingRoles()) != 0 {
		t.Fatalf("%s: unknown item must not claim granting roles, got %v", key, e.GetGrantingRoles())
	}
}

// TestAccessMatchesGateway is the T32 "Done when": two users with different
// roles over the actual reference policies, at least one allowed and one
// denied item per category, the correct granting role, broken policies shown
// as unknown.
func TestAccessMatchesGateway(t *testing.T) {
	t.Run("alice", func(t *testing.T) {
		svc := newTestService(t, []string{
			"agent.ai-agents.cluster-doctor", "mcp.example-agent", "model.example-model",
		})
		entries := listAll(t, svc)
		wantGranted(t, entries, kindModel+"example-model", "model.example-model")
		wantAbsent(t, entries, kindModel+"deepseek-v4.1-flash")
		wantGranted(t, entries, kindMCP+"example-agent", "mcp.example-agent")
		wantAbsent(t, entries, kindMCP+"example-user")
		wantGranted(t, entries, kindAgent+"cluster-doctor", "agent.ai-agents.cluster-doctor")
		wantAbsent(t, entries, kindAgent+"infra-team")
		wantAbsent(t, entries, kindAgent+"streamarr")
		wantUnknown(t, entries, kindModel+"broken-model")
		wantUnknown(t, entries, kindMCP+"broken")
		// Display joins: model route, MCP credential mode, agent catalog info.
		if got := entries[kindModel+"example-model"].GetModel().GetRoute(); got != "agentgateway / example" {
			t.Errorf("model route = %q", got)
		}
		if got := entries[kindMCP+"example-agent"].GetMcpServer().GetCredentialMode(); got != "agent" {
			t.Errorf("example-agent credential mode = %q, want agent", got)
		}
		agent := entries[kindAgent+"cluster-doctor"].GetAgent()
		if agent.GetDisplayName() != "Cluster Doctor" || agent.GetKind() != harnessv1.AgentKind_AGENT_KIND_AGENT {
			t.Errorf("agent display info not joined: %+v", agent)
		}
		if entries[kindAgent+"cluster-doctor"].GetDisplayName() != "Cluster Doctor" {
			t.Errorf("entry display name = %q", entries[kindAgent+"cluster-doctor"].GetDisplayName())
		}
	})
	t.Run("bob", func(t *testing.T) {
		svc := newTestService(t, []string{
			"agent.ai-agents.infra-team", "tool.example-agent.query", "model.deepseek-v4.1-flash",
		})
		entries := listAll(t, svc)
		wantGranted(t, entries, kindModel+"deepseek-v4.1-flash", "model.deepseek-v4.1-flash")
		wantAbsent(t, entries, kindModel+"example-model")
		// A per-tool role grants the server, and is reported as the granting role.
		wantGranted(t, entries, kindMCP+"example-agent", "tool.example-agent.query")
		wantAbsent(t, entries, kindMCP+"example-user")
		wantGranted(t, entries, kindAgent+"infra-team", "agent.ai-agents.infra-team")
		wantAbsent(t, entries, kindAgent+"cluster-doctor")
		if entries[kindAgent+"infra-team"].GetAgent().GetKind() != harnessv1.AgentKind_AGENT_KIND_TEAM {
			t.Errorf("team kind not joined")
		}
		wantUnknown(t, entries, kindModel+"broken-model")
		wantUnknown(t, entries, kindMCP+"broken")
	})
	t.Run("carol-user-mode-and-deny", func(t *testing.T) {
		svc := newTestService(t, []string{"mcp.example-user", "mcp.locked"})
		entries := listAll(t, svc)
		// The agents-only route guard (jwt.act) must not deny the user-mode
		// server: the harness calls it with the user's exchanged token.
		wantGranted(t, entries, kindMCP+"example-user", "mcp.example-user")
		if got := entries[kindMCP+"example-user"].GetMcpServer().GetCredentialMode(); got != "user" {
			t.Errorf("example-user credential mode = %q, want user", got)
		}
		// Deny wins over Allow, even with the granting role.
		wantAbsent(t, entries, kindMCP+"locked")
	})
	t.Run("roles-echoed", func(t *testing.T) {
		svc := newTestService(t, []string{"z-role", "a-role"})
		resp, err := svc.ListAccess(context.Background(), &harnessv1.ListAccessRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.GetRoles()) != 2 || resp.GetRoles()[0] != "a-role" || resp.GetRoles()[1] != "z-role" {
			t.Errorf("roles = %v, want sorted [a-role z-role]", resp.GetRoles())
		}
	})
}

// S8: agents call models with the caller's own token, so an agent the user may call but whose model role they lack
// is flagged (the turn would be refused mid-run); a team is flagged for its members' models too.
func TestAgentWithoutItsModelRoleIsFlagged(t *testing.T) {
	flagged := func(entries map[string]*harnessv1.AccessEntry, key string) []string {
		t.Helper()
		e, ok := entries[key]
		if !ok {
			t.Fatalf("%s missing", key)
		}
		return e.GetUnavailableModelIds()
	}
	// alice may call cluster-doctor (deepseek) but has only the example model.
	alice := listAll(t, newTestService(t, []string{"agent.ai-agents.cluster-doctor", "model.example-model"}))
	if got := flagged(alice, kindAgent+"cluster-doctor"); len(got) != 1 || got[0] != "deepseek-v4.1-flash" {
		t.Errorf("cluster-doctor unavailable models = %v", got)
	}
	// With the role it is clean.
	ok := listAll(t, newTestService(t, []string{"agent.ai-agents.cluster-doctor", "model.deepseek-v4.1-flash"}))
	if got := flagged(ok, kindAgent+"cluster-doctor"); len(got) != 0 {
		t.Errorf("cluster-doctor flagged with its model role: %v", got)
	}
	// The team's own model is granted, its member's is not.
	bob := listAll(t, newTestService(t, []string{"agent.ai-agents.infra-team", "model.example-model"}))
	if got := flagged(bob, kindAgent+"infra-team"); len(got) != 1 || got[0] != "deepseek-v4.1-flash" {
		t.Errorf("infra-team unavailable models = %v, want the member's", got)
	}
	// A user with no model role at all is flagged too.
	if got := flagged(listAll(t, newTestService(t, []string{"agent.ai-agents.cluster-doctor"})), kindAgent+"cluster-doctor"); len(got) != 1 {
		t.Errorf("a plainly missing role is flagged: %v", got)
	}
}

func TestUnauthenticated(t *testing.T) {
	svc, err := NewService(testReader(t), func(context.Context) ([]string, bool) { return nil, false })
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.ListAccess(context.Background(), &harnessv1.ListAccessRequest{})
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("code = %v, want Unauthenticated", connect.CodeOf(err))
	}
}

func TestKindFilterAndPaging(t *testing.T) {
	svc := newTestService(t, []string{"mcp.example-agent", "mcp.example-user", "model.example-model"})
	// MCP entries: example-agent, example-user and the unknown broken server.
	resp, err := svc.ListAccess(context.Background(), &harnessv1.ListAccessRequest{
		Kind: harnessv1.AccessKind_ACCESS_KIND_MCP_SERVER, PageSize: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.GetEntries()) != 2 {
		t.Fatalf("page 1 = %d entries, want 2", len(resp.GetEntries()))
	}
	for _, e := range resp.GetEntries() {
		if e.GetKind() != harnessv1.AccessKind_ACCESS_KIND_MCP_SERVER {
			t.Fatalf("kind filter failed: %+v", e)
		}
	}
	if resp.GetNextPageToken() == "" {
		t.Fatal("want next page token")
	}
	resp2, err := svc.ListAccess(context.Background(), &harnessv1.ListAccessRequest{
		Kind: harnessv1.AccessKind_ACCESS_KIND_MCP_SERVER, PageSize: 2, PageToken: resp.GetNextPageToken(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp2.GetEntries()) != 1 || resp2.GetEntries()[0].GetId() == resp.GetEntries()[0].GetId() {
		t.Fatalf("second page must hold the remaining entry: %+v", resp2.GetEntries())
	}
	if resp2.GetNextPageToken() != "" {
		t.Fatalf("want no third page, got token %q", resp2.GetNextPageToken())
	}
	_, err = svc.ListAccess(context.Background(), &harnessv1.ListAccessRequest{PageToken: "not-a-number"})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("invalid token code = %v", connect.CodeOf(err))
	}
}

func TestCacheTTLAndStaleOnError(t *testing.T) {
	reader := &countingReader{inner: testReader(t)}
	svc, err := NewService(reader, identityFor([]string{"mcp.example-agent"}),
		WithAgentLister(testCatalog()), WithCacheTTL(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	listAll(t, svc)
	listAll(t, svc)
	if got := reader.reads.Load(); got != 1 {
		t.Fatalf("reads = %d, want 1 within TTL", got)
	}
	// A failing refresh keeps serving the last good snapshot.
	reader.fail.Store(true)
	entries := listAll(t, svc)
	wantGranted(t, entries, kindMCP+"example-agent", "mcp.example-agent")

	// TTL 0 re-reads every call.
	fresh := &countingReader{inner: testReader(t)}
	svc2, err := NewService(fresh, identityFor(nil), WithCacheTTL(0))
	if err != nil {
		t.Fatal(err)
	}
	listAll(t, svc2)
	listAll(t, svc2)
	if got := fresh.reads.Load(); got != 2 {
		t.Fatalf("reads = %d, want 2 with TTL 0", got)
	}
	// A cold failure (no cached snapshot) surfaces as Unavailable.
	cold := &countingReader{inner: testReader(t)}
	cold.fail.Store(true)
	svc3, err := NewService(cold, identityFor(nil))
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc3.ListAccess(context.Background(), &harnessv1.ListAccessRequest{})
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("cold failure code = %v, want Unavailable", connect.CodeOf(err))
	}
}

func TestCatalogAbsentOrFailing(t *testing.T) {
	// No catalog wired (T10 not merged): models and MCP still work.
	svc, err := NewService(testReader(t), identityFor([]string{"model.example-model"}))
	if err != nil {
		t.Fatal(err)
	}
	entries := listAll(t, svc)
	wantGranted(t, entries, kindModel+"example-model", "model.example-model")
	for key := range entries {
		if len(key) > len(kindAgent) && key[:len(kindAgent)] == kindAgent {
			t.Fatalf("unexpected agent entry without catalog: %s", key)
		}
	}
	// A failing catalog degrades to no agents, not an error.
	svc2 := newTestService(t, []string{"agent.ai-agents.cluster-doctor"},
		WithAgentLister(stubCatalog{err: context.DeadlineExceeded}))
	entries2 := listAll(t, svc2)
	wantAbsent(t, entries2, kindAgent+"cluster-doctor")
}

func TestNoA2ARoute(t *testing.T) {
	// Only model fixtures: agents are unknown, not silently granted.
	objs := loadTestdata(t, "testdata/agentgateway/models")
	reader := NewClusterReaderFromClient(fakeClient(t, objs))
	svc, err := NewService(reader, identityFor([]string{"agent.ai-agents.cluster-doctor"}), WithAgentLister(testCatalog()))
	if err != nil {
		t.Fatal(err)
	}
	entries := listAll(t, svc)
	wantUnknown(t, entries, kindAgent+"cluster-doctor")
}

package access

import (
	"testing"
)

func mustCompile(t *testing.T, exprs ...string) []compiledRule {
	t.Helper()
	env, err := newCELEnv()
	if err != nil {
		t.Fatal(err)
	}
	rules, err := compileRules(env, exprs)
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func TestDecidePerRoleGranting(t *testing.T) {
	allow := mustCompile(t, `("model." + llmRequest.model) in jwt.resource_access["agentgateway"].roles`)
	d := decide(allow, nil, itemContext{path: "/v1/chat/completions", model: "example-model"},
		[]string{"model.example-model", "model.other", "mcp.example-agent"})
	if !d.allowed || d.unknown != "" {
		t.Fatalf("decision = %+v", d)
	}
	if len(d.granting) != 1 || d.granting[0] != "model.example-model" {
		t.Fatalf("granting = %v, want [model.example-model]", d.granting)
	}
}

func TestDecideMultiRoleRuleFallback(t *testing.T) {
	// A rule needing two roles at once: no single role grants it, so all the
	// user's roles are reported (documented limit of per-role attribution).
	allow := mustCompile(t, `"a" in jwt.realm_access.roles && "b" in jwt.realm_access.roles`)
	d := decide(allow, nil, itemContext{}, []string{"a", "b"})
	if !d.allowed {
		t.Fatalf("decision = %+v", d)
	}
	if len(d.granting) != 2 {
		t.Fatalf("granting = %v, want both roles", d.granting)
	}
	d2 := decide(allow, nil, itemContext{}, []string{"a"})
	if d2.allowed {
		t.Fatal("one of two required roles must not grant")
	}
}

func TestDecideDenyWins(t *testing.T) {
	allow := mustCompile(t, `"mcp.t" in jwt.realm_access.roles`)
	deny := mustCompile(t, `mcp.tool.name.startsWith("delete_")`)
	ic := itemContext{target: "t", tool: "delete_all"}
	if d := decide(allow, deny, ic, []string{"mcp.t"}); d.allowed || d.unknown != "" {
		t.Fatalf("deny must win: %+v", d)
	}
	ic.tool = "query"
	if d := decide(allow, deny, ic, []string{"mcp.t"}); !d.allowed {
		t.Fatalf("non-denied tool must pass: %+v", d)
	}
}

func TestDecideToolRoleHeuristic(t *testing.T) {
	allow := mustCompile(t, `("mcp." + mcp.tool.target) in jwt.realm_access.roles || ("tool." + mcp.tool.target + "." + mcp.tool.name) in jwt.realm_access.roles`)
	d := decide(allow, nil, itemContext{target: "utils"}, []string{"tool.utils.calc", "mcp.other"})
	if !d.allowed || len(d.granting) != 1 || d.granting[0] != "tool.utils.calc" {
		t.Fatalf("decision = %+v, want granting [tool.utils.calc]", d)
	}
	// A tool role for another server grants nothing here.
	d2 := decide(allow, nil, itemContext{target: "utils"}, []string{"tool.loki.query"})
	if d2.allowed {
		t.Fatal("tool role of another target must not grant")
	}
}

func TestDecideNoRulesIsOpen(t *testing.T) {
	d := decide(nil, nil, itemContext{}, []string{"anything"})
	if !d.allowed || len(d.granting) != 0 {
		t.Fatalf("no authorization policy = open to authenticated users: %+v", d)
	}
}

func TestDecideEvaluationErrorIsUnknown(t *testing.T) {
	// Compiles (dyn maps), but the claim path does not exist at evaluation.
	allow := mustCompile(t, `jwt.nonexistent.field == "x"`)
	d := decide(allow, nil, itemContext{}, []string{"a"})
	if d.unknown == "" || d.allowed {
		t.Fatalf("evaluation error must surface as unknown: %+v", d)
	}
}

func TestDelegationGuardFalseForPlainUser(t *testing.T) {
	// The optional A2A member-calls rule: a plain user has no act claim.
	allow := mustCompile(t, `has(jwt.act) && "agent.member-calls" in jwt.realm_access.roles`)
	d := decide(allow, nil, itemContext{path: "/agents/ai-agents/x"}, []string{"agent.member-calls"})
	if d.allowed {
		t.Fatal("jwt.act guard must not match a plain user")
	}
}

func TestWithoutDelegationGuards(t *testing.T) {
	guard := mustCompile(t, `has(jwt.act) && jwt.azp == jwt.act.sub && jwt.azp in ["kagent-x"]`)
	role := mustCompile(t, `"mcp.t" in jwt.realm_access.roles`)
	rs := ruleSet{allow: guard}
	if got := withoutDelegationGuards(rs); len(got.allow) != 0 || len(got.deny) != 0 {
		t.Fatalf("pure delegation guard must be dropped: %+v", got)
	}
	mixed := ruleSet{allow: append(append([]compiledRule(nil), guard...), role...)}
	if got := withoutDelegationGuards(mixed); len(got.allow) != 1 || got.allow[0].refsAct {
		t.Fatalf("mixed policy must keep the role rule: %+v", got)
	}
}

func TestClientRolesAreEvaluatedOnTheirOwnClaimPath(t *testing.T) {
	allow := mustCompile(t, `("model." + llmRequest.model) in jwt.resource_access["agentgateway"].roles`)
	ic := itemContext{path: "/v1/chat/completions", model: "m"}
	holder := roleSet{realm: []string{"agent.x"}, clients: map[string][]string{"agentgateway": {"model.m"}}}
	if d := decideSet(allow, nil, ic, holder); !d.allowed || len(d.granting) != 1 || d.granting[0] != "model.m" {
		t.Fatalf("%+v", d)
	}
	realmOnly := roleSet{realm: []string{"model.m"}, clients: map[string][]string{}}
	if d := decideSet(allow, nil, ic, realmOnly); d.allowed {
		t.Fatalf("a realm role must not satisfy a client-role rule: %+v", d)
	}
	otherClient := roleSet{clients: map[string][]string{"other": {"model.m"}}}
	if d := decideSet(allow, nil, ic, otherClient); d.allowed {
		t.Fatalf("a role of another client must not count: %+v", d)
	}
	// Legacy flat mode still places the list on both paths.
	if d := decide(allow, nil, ic, []string{"model.m"}); !d.allowed {
		t.Fatalf("%+v", d)
	}
}

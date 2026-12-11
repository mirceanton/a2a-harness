package access

import (
	"fmt"
	"sort"
	"strings"

	"github.com/google/cel-go/cel"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// objKey identifies a cluster object. targetRefs omit the namespace for
// same-namespace targets, so refs resolve against the policy's namespace.
type objKey struct{ namespace, name string }

func keyOf(u *unstructured.Unstructured) objKey {
	return objKey{u.GetNamespace(), u.GetName()}
}

func refKey(ref map[string]any, defaultNS string) objKey {
	ns, _ := ref["namespace"].(string)
	if ns == "" {
		ns = defaultNS
	}
	name, _ := ref["name"].(string)
	return objKey{ns, name}
}

func refKind(ref map[string]any) (group, kind string) {
	group, _ = ref["group"].(string)
	kind, _ = ref["kind"].(string)
	return group, kind
}

// parseObjects turns the raw gateway config into the compiled snapshot.
// Shapes it does not understand are skipped; policies that fail to compile
// mark the items they guard as unknown (ruleSet.err), never crash the parse.
func parseObjects(o *Objects) (*snapshot, error) {
	env, err := newCELEnv()
	if err != nil {
		return nil, fmt.Errorf("CEL environment: %w", err)
	}

	// Backends: one A2A backend serves every agent; MCP backends carry one
	// item per target (the <target> in the role names). Items are allocated
	// individually so policy attachment can hold stable pointers.
	a2aBackends := map[objKey]bool{}
	mcpItems := map[objKey][]*mcpItem{}
	for i := range o.Backends {
		b := &o.Backends[i]
		key := keyOf(b)
		if _, found, _ := unstructured.NestedMap(b.Object, "spec", "a2a"); found {
			a2aBackends[key] = true
		}
		targets, _, _ := unstructured.NestedSlice(b.Object, "spec", "mcp", "targets")
		for _, t := range targets {
			tm, ok := t.(map[string]any)
			if !ok {
				continue
			}
			if name, _ := tm["name"].(string); name != "" {
				mcpItems[key] = append(mcpItems[key], &mcpItem{target: name})
			}
		}
	}

	// HTTPRoutes: an A2A route references an A2A backend or matches the
	// /agents/ prefix (T09's pattern; CEL request.path is the original path).
	a2aRoutes := map[objKey]bool{}
	routeBackends := map[objKey][]objKey{}
	for i := range o.Routes {
		r := &o.Routes[i]
		key := keyOf(r)
		rules, _, _ := unstructured.NestedSlice(r.Object, "spec", "rules")
		isA2A := false
		for _, rule := range rules {
			rm, ok := rule.(map[string]any)
			if !ok {
				continue
			}
			refs, _, _ := unstructured.NestedSlice(rm, "backendRefs")
			for _, ref := range refs {
				refm, ok := ref.(map[string]any)
				if !ok {
					continue
				}
				if g, k := refKind(refm); k == "AgentgatewayBackend" && (g == "agentgateway.dev" || g == "") {
					bk := refKey(refm, r.GetNamespace())
					routeBackends[key] = append(routeBackends[key], bk)
					if a2aBackends[bk] {
						isA2A = true
					}
				}
			}
			matches, _, _ := unstructured.NestedSlice(rm, "matches")
			for _, m := range matches {
				mm, ok := m.(map[string]any)
				if !ok {
					continue
				}
				if path, _, _ := unstructured.NestedString(mm, "path", "value"); strings.HasPrefix(path, "/agents/") {
					isA2A = true
				}
			}
		}
		if isA2A {
			a2aRoutes[key] = true
		}
	}

	// Models: authorization is inline on the AgentgatewayModel.
	modelItems := map[objKey]*modelItem{}
	for i := range o.Models {
		m := &o.Models[i]
		provider, _, _ := unstructured.NestedString(m.Object, "spec", "provider")
		if override, _, _ := unstructured.NestedString(m.Object, "spec", "custom", "providerOverride"); override != "" {
			provider = override
		}
		if provider == "" {
			provider = "custom"
		}
		item := &modelItem{name: m.GetName(), provider: provider}
		authz, _, _ := unstructured.NestedMap(m.Object, "spec", "policies", "authorization")
		item.rules = parseAuthz(env, authz, m.GetName())
		modelItems[keyOf(m)] = item
	}

	snap := &snapshot{a2aFound: len(a2aRoutes) > 0}

	// Policies attach by targetRefs. Several policies may guard one item;
	// their Allow/Deny expressions merge (the reference tool-deny pattern).
	for i := range o.Policies {
		p := &o.Policies[i]
		pname := p.GetNamespace() + "/" + p.GetName()
		trafficAuthz, _, _ := unstructured.NestedMap(p.Object, "spec", "traffic", "authorization")
		traffic := parseAuthz(env, trafficAuthz, pname)
		backendMcpAuthz, _, _ := unstructured.NestedMap(p.Object, "spec", "backend", "mcp", "authorization")
		backendMcp := parseAuthz(env, backendMcpAuthz, pname)
		_, hasSecret, _ := unstructured.NestedMap(p.Object, "spec", "backend", "auth", "secretRef")
		_, hasExtAuth, _ := unstructured.NestedMap(p.Object, "spec", "backend", "extAuth")
		refs, _, _ := unstructured.NestedSlice(p.Object, "spec", "targetRefs")
		for _, ref := range refs {
			rm, ok := ref.(map[string]any)
			if !ok {
				continue
			}
			group, kind := refKind(rm)
			key := refKey(rm, p.GetNamespace())
			switch {
			case kind == "HTTPRoute" && (group == "gateway.networking.k8s.io" || group == ""):
				if a2aRoutes[key] {
					snap.a2aRules.merge(traffic)
					continue
				}
				// Route-level MCP Allow policies made only of jwt.act
				// expressions are agent-on-behalf-of delegation guards
				// (auth/on-behalf-of.yaml): the harness calls with exchanged
				// tokens carrying the user's roles, so they do not restrict
				// what the user may use. Drop them, keep anything else.
				for _, bk := range routeBackends[key] {
					for _, item := range mcpItems[bk] {
						item.rules.merge(withoutDelegationGuards(traffic))
					}
				}
			case kind == "AgentgatewayBackend" && (group == "agentgateway.dev" || group == ""):
				if a2aBackends[key] {
					snap.a2aRules.merge(traffic)
				}
				for _, item := range mcpItems[key] {
					item.rules.merge(backendMcp)
					item.rules.merge(traffic)
					if hasExtAuth {
						item.credentialMode = "user"
					} else if hasSecret {
						item.credentialMode = "agent"
					}
				}
			case kind == "AgentgatewayModel" && (group == "agentgateway.dev" || group == ""):
				if item, ok := modelItems[key]; ok {
					item.rules.merge(traffic)
				}
			default:
				// Gateway-wide JWT authentication, unknown kinds: not
				// per-item authorization, nothing to compute.
			}
		}
	}

	for _, item := range modelItems {
		snap.models = append(snap.models, *item)
	}
	for _, items := range mcpItems {
		for _, item := range items {
			snap.mcps = append(snap.mcps, *item)
		}
	}
	sort.Slice(snap.models, func(i, j int) bool { return snap.models[i].name < snap.models[j].name })
	sort.Slice(snap.mcps, func(i, j int) bool { return snap.mcps[i].target < snap.mcps[j].target })
	return snap, nil
}

// parseAuthz compiles one authorization block. A missing block is no rules
// (open to any authenticated user); a malformed one is an unknown reason.
func parseAuthz(env *cel.Env, authz map[string]any, policyName string) ruleSet {
	if len(authz) == 0 {
		return ruleSet{}
	}
	action, _, _ := unstructured.NestedString(authz, "action")
	exprs, found, err := unstructured.NestedStringSlice(authz, "policy", "matchExpressions")
	if err != nil || !found {
		return ruleSet{err: fmt.Sprintf("policy %s: unsupported authorization shape (want policy.matchExpressions)", policyName)}
	}
	rules, cerr := compileRules(env, exprs)
	if cerr != nil {
		return ruleSet{err: fmt.Sprintf("policy %s: %v", policyName, cerr)}
	}
	switch action {
	case "Deny":
		return ruleSet{deny: rules}
	case "Allow", "":
		return ruleSet{allow: rules}
	default:
		return ruleSet{err: fmt.Sprintf("policy %s: unknown authorization action %q", policyName, action)}
	}
}

// withoutDelegationGuards removes Allow expressions that inspect jwt.act. If
// that leaves no Allow expression, the whole policy is a delegation guard and
// contributes nothing. Deny expressions stay: they evaluate false for a plain
// user naturally.
func withoutDelegationGuards(rs ruleSet) ruleSet {
	if rs.err != "" || len(rs.allow) == 0 {
		return rs
	}
	var kept []compiledRule
	for _, r := range rs.allow {
		if !r.refsAct {
			kept = append(kept, r)
		}
	}
	if len(kept) == 0 {
		return ruleSet{}
	}
	return ruleSet{allow: kept, deny: rs.deny}
}

package access

import (
	"fmt"
	"sort"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/ext"
)

// itemContext carries the synthetic request facts used to evaluate one item's
// authorization rules: the request path the gateway would see, and the
// llmRequest / mcp variables the model and MCP rules reference.
type itemContext struct {
	path   string // request.path
	model  string // llmRequest.model
	target string // mcp.tool.target
	tool   string // mcp.tool.name
}

// compiledRule is one CEL matchExpression, compiled once per policy snapshot.
// refsAct marks expressions that inspect jwt.act: for a plain user (no act
// claim) they are always false, and route-level MCP Allow policies made only
// of them are delegation guards, not user restrictions (see parse.go).
type compiledRule struct {
	src     string
	prog    cel.Program
	refsAct bool
}

// newCELEnv declares the variables the reference policies use. Everything is
// a dyn-valued map so claim paths like jwt.resource_access["agentgateway"].roles
// resolve against the synthetic activation without a JWT schema.
func newCELEnv() (*cel.Env, error) {
	return cel.NewEnv(
		ext.Strings(), // split / startsWith / endsWith, as in the gateway's CEL
		cel.Variable("jwt", cel.MapType(cel.StringType, cel.DynType)),
		cel.Variable("request", cel.MapType(cel.StringType, cel.DynType)),
		cel.Variable("llmRequest", cel.MapType(cel.StringType, cel.DynType)),
		cel.Variable("mcp", cel.MapType(cel.StringType, cel.DynType)),
	)
}

func compileRules(env *cel.Env, exprs []string) ([]compiledRule, error) {
	rules := make([]compiledRule, 0, len(exprs))
	for _, src := range exprs {
		ast, issues := env.Compile(src)
		if issues != nil && issues.Err() != nil {
			return nil, fmt.Errorf("expression %q: %w", src, issues.Err())
		}
		prog, err := env.Program(ast)
		if err != nil {
			return nil, fmt.Errorf("expression %q: %w", src, err)
		}
		rules = append(rules, compiledRule{src: src, prog: prog, refsAct: strings.Contains(src, "jwt.act")})
	}
	return rules, nil
}

// activation builds the synthetic JWT and request variables. The user's roles
// are placed in both claim paths the policies use (realm_access.roles and
// resource_access.agentgateway.roles): T05's Identity returns one flat role
// list, so realm and client roles cannot be told apart here. No act claim is
// set — Access is computed for the plain user, and agent-on-behalf-of guards
// (jwt.act) never apply to them.
func activation(roles []string, ic itemContext) map[string]any {
	if roles == nil {
		roles = []string{}
	}
	return map[string]any{
		"jwt": map[string]any{
			"realm_access": map[string]any{"roles": roles},
			"resource_access": map[string]any{
				"agentgateway": map[string]any{"roles": roles},
			},
			"azp": "harness",
			"sub": "access-check",
		},
		"request":    map[string]any{"path": ic.path, "headers": map[string]any{}},
		"llmRequest": map[string]any{"model": ic.model},
		"mcp":        map[string]any{"tool": map[string]any{"target": ic.target, "name": ic.tool}},
	}
}

// evalAny reports whether any expression matches (AgentGateway OR semantics
// within one matchExpressions list). An evaluation error is returned, never
// treated as a match.
func evalAny(rules []compiledRule, act map[string]any) (bool, error) {
	for _, r := range rules {
		val, _, err := r.prog.Eval(act)
		if err != nil {
			return false, fmt.Errorf("expression %q: %w", r.src, err)
		}
		if b, ok := val.Value().(bool); ok && b {
			return true, nil
		}
	}
	return false, nil
}

// decision is the outcome of evaluating one item's rules for one user.
type decision struct {
	allowed  bool
	granting []string // the user's roles that make an Allow rule true
	unknown  string   // non-empty: rules could not be parsed/evaluated
}

// toolForRole derives the synthetic mcp.tool.name when evaluating a single
// role: a per-tool role tool.<target>.<tool> literally names the tool it
// grants, so the rule is evaluated with that tool. Other roles use ic.tool.
// Limit: the tool is assumed to exist on the server (the gateway would hide a
// non-existent tool from tools/list; the catalog check belongs to T28).
func toolForRole(ic itemContext, role string) string {
	prefix := "tool." + ic.target + "."
	if strings.HasPrefix(role, prefix) {
		return strings.TrimPrefix(role, prefix)
	}
	return ic.tool
}

// decide evaluates Allow/Deny rules for one item. Deny wins over Allow. The
// granting roles are found by evaluating the rules with each role alone (with
// the tool name a per-tool role encodes); a rule that needs several roles at
// once is caught by the full-set evaluation, and then all the user's roles are
// reported (documented limit of per-role attribution). Items without Allow
// rules are open to any authenticated user.
func decide(allow, deny []compiledRule, ic itemContext, roles []string) decision {
	var granting []string
	for _, role := range roles {
		ric := ic
		ric.tool = toolForRole(ic, role)
		act := activation([]string{role}, ric)
		if denied, err := evalAny(deny, act); err != nil {
			return decision{unknown: "deny policy evaluation failed: " + err.Error()}
		} else if denied {
			continue // this role's tool is denied; others may still grant
		}
		if ok, err := evalAny(allow, act); err != nil {
			return decision{unknown: "authorization policy evaluation failed: " + err.Error()}
		} else if ok {
			granting = append(granting, role)
		}
	}
	// Full set: multi-role rules, and a Deny that needs several roles wins
	// over everything.
	act := activation(roles, ic)
	if denied, err := evalAny(deny, act); err != nil {
		return decision{unknown: "deny policy evaluation failed: " + err.Error()}
	} else if denied {
		return decision{}
	}
	fullSet, err := evalAny(allow, act)
	if err != nil {
		return decision{unknown: "authorization policy evaluation failed: " + err.Error()}
	}
	if len(granting) == 0 && !fullSet && len(allow) > 0 {
		return decision{}
	}
	if len(granting) == 0 && fullSet {
		granting = append([]string(nil), roles...)
	}
	sort.Strings(granting)
	return decision{allowed: true, granting: granting}
}

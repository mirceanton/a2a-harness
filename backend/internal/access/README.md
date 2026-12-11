# access — the Access tab, computed from the gateway's own policies

T32. Lists the models, MCP servers, and agents and teams a user may use, by
evaluating the **same AgentGateway policies the gateway enforces** — never a
separate mapping (design.md §Access).

- `ClusterReader` reads `AgentgatewayPolicy`, `AgentgatewayBackend`,
  `AgentgatewayModel` (`agentgateway.dev/v1alpha1`) and `HTTPRoute` with a
  dynamic client (in-cluster, or `HARNESS_KUBECONFIG` in development).
- `parse.go` maps policies to items: models from `AgentgatewayModel` inline
  authorization, MCP servers from backend `mcp.targets` + backend/route
  policies, agents from the A2A route's CEL rule (T09's `split("/agents/")`
  pattern). Parsed snapshots are cached (`WithCacheTTL`, default 30 s); a
  failing refresh keeps serving the last good snapshot.
- `cel.go` evaluates the actual CEL expressions with **cel-go** (string
  extensions included) against a synthetic `jwt` carrying the user's roles in
  both `realm_access.roles` and `resource_access.agentgateway.roles`, plus
  `request.path`, `llmRequest.model` and `mcp.tool.*` per item.
- **Granting role**: each role is evaluated alone; the roles that make an
  Allow rule true are reported. Limits (documented in code): a rule needing
  several roles at once reports all the user's roles; a per-tool role
  `tool.<target>.<tool>` is evaluated with the tool it names (assumed to exist
  — the catalog check is T28's); T05's flat role list cannot distinguish realm
  from client roles, so both claim paths carry it.
- Deny wins over Allow. Route-level MCP Allow policies made only of `jwt.act`
  expressions are agent-on-behalf-of delegation guards and do not restrict
  user access (the harness calls with exchanged tokens). Unparseable or
  unknown policy shapes surface the item with `unknown_reason`, never crash.

## Wiring (T05 / T33)

`ListAccess` is a **plain method**, not a Connect handler: only one
ProfileService may be registered and T05/T33 own it. Their handler delegates:

```go
svc, err := access.RegisterAccess(ctx, d, r, identity, catalog) // one line
// identity: func(ctx) ([]string, bool) built from auth.FromContext (T05)
// catalog:  access.AgentLister adapter over the T10 agent catalog

func (h profileHandler) ListAccess(ctx context.Context, req *connect.Request[harnessv1.ListAccessRequest]) (*connect.Response[harnessv1.ListAccessResponse], error) {
    resp, err := svc.ListAccess(ctx, req.Msg)
    if err != nil { return nil, err }
    return connect.NewResponse(resp), nil
}
```

`Module` is provided but deliberately not in `modules.All()` yet; nothing is
registered besides a readiness check (policies readable). Denied items are
omitted from the response; `roles` echoes the caller's sorted roles.

## Tests

Fixtures are the actual `examples/agentgateway` YAML plus the T27 gitops
identity bundle (`testdata/gitops/identity.yaml`) and extra cases (second
model, broken CEL, deny-wins server), loaded into a **fake dynamic client**.
Two users with different roles cover allowed/denied items per category, the
granting role, per-tool roles, user-mode MCP behind the agents-only guard,
unknown policies, paging, kind filter, cache TTL and stale-on-error.

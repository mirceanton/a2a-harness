# Template input schema

The render package (`gitops/render`, CLI `gitops/cmd/render`) takes one JSON
document per agent or team — the exact payload of the **New agent** / **New
team** forms (design.md §GitOps, mockups `NewAgent` / `NewTeam`). T28 builds
these payloads from the forms and the cluster catalog; the examples live in
[`gitops/examples/inputs/`](../examples/inputs/).

```sh
go run ./cmd/render -kind agent -in examples/inputs/agent-media.json -out agents/media-agent
go run ./cmd/render -kind team  -in examples/inputs/team-media.json  -out teams/media-team
```

`-kind` may be omitted when the JSON carries a `kind` field. The output is a
complete `agents/<name>/` or `teams/<name>/` directory: the bundle files and a `kustomization.yaml`, flat, with no per-agent Flux Kustomization (see
[`gitops/README.md`](../README.md) for the layout and Flux wiring).

## Agent input

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `kind` | `"agent"` | no | default `agent` |
| `name` | string | yes | DNS label (lowercase, digits, `-`, ≤63). Becomes the Agent name; companions are `kagent-<name>-*` |
| `description` | string | yes | published in the agent card (`template.inline.description`) |
| `iconUrl` | string | no | absolute http(s) URL → `harness.mirceanton.com/icon-url` annotation (S4: the card has no icon field; the app reads the annotation) |
| `model` | string | no | gateway model id; default `deepseek-v4.1-flash` (cheapest). Maps the `model.<model>` role on client `agentgateway` |
| `instructions` | string | yes | system prompt → ConfigMap `kagent-<name>-prompt`, key `prompt.md` |
| `credentialRef` | string | no | name of a Secret **already in Git** (SOPS). Renders get-only RBAC for the worker SA + `harness.mirceanton.com/credential-ref` annotation; CI checks the Secret exists in the repo. New secrets go in with SOPS first |
| `mcpServers` | array | no | one entry per selected MCP server (below) |

### `mcpServers[]`

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `name` | string | yes | catalog server name (`utils`, `truenas`, …). Renders `RemoteMCPServer <agent>-<name>` at `https://mcp-gw.home.mirceanton.com/mcp/<name>` |
| `description` | string | no | RemoteMCPServer description; default `<name> MCP via AgentGateway` |
| `role` | string \| null | no | shared Keycloak role for the server. Omitted/null → `mcp.<name>`; explicit `""` → no server-level mapping (per-tool roles only); other value → mapped as given. The role must already be defined in Git (e.g. `mcp.utils` in `apps/ai/utils-mcp`) |
| `tools` | array | yes | the individual tools to bind (below); at least one |

### `mcpServers[].tools[]`

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `name` | string | yes | tool name as served by the MCP server (`utils_calculate`) |
| `requireApproval` | bool | no | human approval gate (S3). Approval is **binding-level**: the renderer splits each server into a free binding and a `requireApproval: true` binding |
| `role` | string | no | per-tool Keycloak role (`tool.<server>.<tool>`) defined elsewhere in Git; mapped in addition to the server role |

## Team input

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `kind` | `"team"` | no | default `team` |
| `name` | string | yes | DNS label; the lead Agent's name |
| `description` | string | yes | published in the team's agent card |
| `iconUrl` | string | no | as for agents |
| `model` | string | no | **lead model**; default `deepseek-v4.1-flash`. Compiled members run under the lead's model and identity (S2) |
| `style` | `"parallel"` \| `"sequential"` | no | how the lead works: ask members in parallel then combine (default), or one at a time in the order that fits. Encoded in the generated lead prompt |
| `instructions` | string | no | extra instructions for the lead, appended to the generated lead prompt |
| `members` | array | yes | ≥1 member (below). Members must be **existing specialized agents** in Git — never teams (CI enforces; at most one level of nesting) |

### `members[]`

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `name` | string | yes | the member agent's name; must exist under `agents/<name>/` with `harness.mirceanton.com/kind: agent`. Becomes the `subAgent` tool name and the `team-members` annotation entry |
| `description` | string | yes | the `subAgent` binding description the lead routes on (fill from the member's card) |
| `instructions` | string | yes | the member's behaviour, compiled into `AgentTemplate <team>-<member>` as an inline `systemPrompt` (the S2-proven shape) |
| `mcpServers` | array | no | the member's tools, same shape as the agent input. The team renders the **union** of member servers as `<team>-<server>` RemoteMCPServers under the lead's identity; each member keeps its own tool allowlist and approval flags in its template |

Members carry no `model` or `credentialRef`: the compiled subagent runs inside
the lead's Actor under the **lead's** ModelConfig, token and RBAC (S2 live
verification). A member's own credentials apply when it is chatting directly,
not inside the team. Conflicting server roles between members are a render
error.

## What gets rendered

Files per directory: `kustomization.yaml` (kustomize config, `namespace: ai-agents`), `identity.yaml`, `runtime.yaml`,
`agent.yaml`, `credential-access.yaml`, `prompt.configmap.yaml` and, for teams, `members.yaml`. Identity and token
objects keep `kustomize.toolkit.fluxcd.io/prune: disabled`.

Per agent (~15 objects, S4 Q5): worker ServiceAccount, credential-provider
Role/RoleBinding, prompt ConfigMap, Password generator + ExternalSecret oidc
(stamps `external-secrets.io/type: webhook`), KeycloakClient
(`clientSecretRef.create: false`, token-exchange attribute, S5) + `act.sub`
hardcoded-claim mapper, Webhook generator + ExternalSecret token, ModelConfig,
`model.<model>` + MCP role mappings, one RemoteMCPServer per server, WorkerPool
(gvisor), Harness, Agent. A team adds one AgentTemplate per member and the
`harness.mirceanton.com/team-members` annotation; the lead Agent binds members
as native `subAgent` tools — **never** controller-MCP `invoke_agent` (S2: that
path bypasses approval gates).

Annotations stamped on the Agent (S4 Q4): `harness.mirceanton.com/kind`
(`agent`/`team`), `icon-url` (when given), `team-members` (teams, JSON array of
`{"namespace","name"}`), `credential-ref` (when given). Every object carries
`app.kubernetes.io/part-of: harness`.
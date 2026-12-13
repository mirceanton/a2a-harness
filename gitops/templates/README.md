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
| `model` | string | no | gateway model id; default `deepseek-v4.1-flash` (cheapest). The ModelConfig uses `tokenPassthrough` (S8): the caller's own token is the model credential, so the user needs the gateway's `model.<model>` role; nothing is mapped for the agent |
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
| `model` | string | no | **lead model**; default `deepseek-v4.1-flash`. Members keep their own ModelConfig; the whole tree calls models with the caller's token (S8) |
| `style` | `"parallel"` \| `"sequential"` | no | accepted for form compatibility, **no effect**: Kagent 1.0.2 runs `subAgent` members as a handoff (the lead transfers the chat to one member, who answers and may transfer back), never in parallel (S8) |
| `instructions` | string | no | extra instructions for the lead, appended to the generated lead prompt |
| `members` | array | yes | ≥1 member (below). Members must be **existing specialized agents** in Git — never teams (CI enforces; at most one level of nesting) |

### `members[]`

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `name` | string | yes | the member agent's name; must exist under `agents/<name>/` with `harness.mirceanton.com/kind: agent`. Becomes the `subAgent` tool name and the `team-members` annotation entry |
| `description` | string | yes | the `subAgent` binding description the lead routes on (fill from the member's card) |
| `instructions` | string | yes | the member's behaviour, compiled into `AgentTemplate <team>-<member>` as an inline `systemPrompt`; a handoff rule (answer directly, transfer back to the lead when the rest is not yours) is appended |
| `mcpServers` | array | no | the member's tools (allowlist and approval flags), same shape as the agent input. The template binds the **member agent's own** RemoteMCPServers `<member>-<server>`, so each member's `headersFrom` credential is preserved; roles on the servers belong to the member agent and are ignored here |

A member's AgentTemplate keeps its own ModelConfig (`<member>`), prompt, tools and
RemoteMCPServers, so the member agent must exist (CI checks). The lead holds no
credential: no identity.yaml is rendered, and the credential-provider Role lists
the member token Secrets the compiled runtime needs (`kagent-<member>-token`).

## What gets rendered

Files per directory: `kustomization.yaml` (kustomize config, `namespace: ai-agents`), `identity.yaml` (agents only),
`runtime.yaml`, `agent.yaml`, `credential-access.yaml`, `prompt.configmap.yaml` and, for teams, `members.yaml`. Identity and token
objects keep `kustomize.toolkit.fluxcd.io/prune: disabled`.

Per agent (~15 objects, S4 Q5): worker ServiceAccount, credential-provider
Role/RoleBinding, prompt ConfigMap, Password generator + ExternalSecret oidc
(stamps `external-secrets.io/type: webhook`), KeycloakClient
(`clientSecretRef.create: false`, token-exchange attribute, S5) + `act.sub`
hardcoded-claim mapper, Webhook generator + ExternalSecret token, ModelConfig
(`tokenPassthrough`, no model credential), MCP role mappings (the client token
only authenticates the agent's MCP routes), one RemoteMCPServer per server, WorkerPool
(gvisor), Harness, Agent. A team has no identity objects and no RemoteMCPServers
of its own: it adds one AgentTemplate per member (binding the members' own
servers) and the `harness.mirceanton.com/team-members` annotation; the lead Agent binds members
as native `subAgent` tools — **never** controller-MCP `invoke_agent` (S2: that
path bypasses approval gates).

Annotations stamped on the Agent (S4 Q4): `harness.mirceanton.com/kind`
(`agent`/`team`), `icon-url` (when given), `team-members` (teams, JSON array of
`{"namespace","name"}`), `credential-ref` (when given). Every object carries
`app.kubernetes.io/part-of: harness`.
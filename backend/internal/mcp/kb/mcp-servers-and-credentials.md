# MCP servers, tools and credentials

## The catalog

`list_mcp_servers` returns the cluster's MCP servers and their tools (default) or the subset a model chat may
use (`for_model_chat: true`). Each server has an id, description, a `credential_mode` and its tools. An agent
binds a server by listing the exact `tool_names` to enable; a server with no tools listed is not used. Some
tools are marked `requires_approval`.

## Credential modes

Every MCP server declares in Git which identity it runs as. Three modes:

- **agent** — a bot or service-account credential shared by everyone (a static key the gateway adds). For
  search APIs, clocks, read-only tools, anything with a team credential.
- **caller-token passthrough** — the user's own Keycloak token; the server verifies it itself. This is how
  this harness endpoint runs.
- **user** — the user's own key at the upstream app (GitHub, Firefly III, Navidrome). The user connects their
  account on Profile → Connected apps; the gateway asks the harness credential hook for that user's token on
  every call. No agent ever holds a user's upstream token.

`credential_mode` on a catalog entry tells which applies. A user-mode server the user has not connected fails
with a Connect prompt, not a bare error.

## Binding tools to an agent

In a change's `tools`, each entry is `{server_id, tool_names, approval_tool_names}`. List the exact tools;
`approval_tool_names` (a subset) pauses for human approval. Tool references are checked against the cluster
catalog fail-closed.

## The same-origin rule

Kagent canonicalizes egress credentials per (origin, header). For a **single agent**, if it uses any
token-passthrough server, every MCP server on that same gateway origin must also use token passthrough —
mixing passthrough with static-header servers on one origin is rejected. For a **team**, members share one
MCP identity (a single team service-account whose roles are the union of the members' tool roles); per-member
tool allowlists and approval flags are still enforced agent-side. This is why an agent's server choices must
be consistent about credential mode on a shared origin.
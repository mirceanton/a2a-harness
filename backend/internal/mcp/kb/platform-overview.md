# Platform overview

a2a-harness is a self-hosted chat and agent platform. Users sign in with Keycloak and talk to models or to
specialized agents and teams; automations run agents on schedules or webhooks; every model call is metered
per user. The parts:

- **Harness app** — the web UI, the Go API and worker, Postgres for user-owned state. This MCP endpoint is
  part of the API.
- **Kagent** — the Kubernetes agent controller. Agents and teams are cluster resources with prompts, model
  configs and MCP tool bindings, deployed from Git by Flux.
- **AgentGateway** — the single gateway in front of models (llm listener), agents (a2a listener), MCP servers
  (mcp listener) and speech (audio listener). It authenticates Keycloak JWTs, authorizes on the user's roles
  and enforces per-user token budgets.
- **Keycloak** — identity. Users, groups, realm roles and per-client roles decide what each user may call.

## What this MCP endpoint is

The harness MCP server lets an assistant manage the platform as the calling user: discover models, agents,
teams and MCP servers, see the user's access and usage, propose agent and team changes through the GitOps
pull-request flow, and manage the user's automations. It is exposed through AgentGateway's mcp listener in
caller-token passthrough mode: the gateway forwards the user's own Keycloak token and the harness verifies it.
Every tool acts as that user — there is no shared service identity and no privilege beyond the user's own.

## Identity and permissions

- Any signed-in user can list, read their own access and usage, propose new agents and teams, and manage
  their own automations.
- Editing or deleting agents and teams requires the harness-admin role and only works on app-managed agents
  (ones the app created through its GitOps flow).
- Approving tool approvals and merging pull requests are human actions and are not exposed here.
- A Keycloak user who has never signed in to the harness web app has no harness user record and is refused;
  sign in once in the web app first.
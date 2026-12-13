# Implementation tasks

Each task is sized for one subagent. Before starting, every agent reads [design.md](design.md) and the screens in [mockups/](../mockups/README.md) that its task names. Tasks list what they depend on; a task can start once all of its dependencies are merged. Work is grouped into checkpoints, each a deployable proof of concept that is validated live before the next one starts.

## Rules for every task

- **Stay in your area.** Each task names the folders it owns. Touch files outside them only where the task says so.
- **The API contract is shared.** `proto/` is owned by T02. Other tasks may add messages or RPCs to it, in the same PR as the code that uses them, without changing existing fields.
- **The database is shared.** Migrations live in `backend/migrations/`. Add a new migration file; never edit a merged one.
- **Mock what isn't built yet.** Frontend tasks can start from the generated TypeScript client against mock data; backend tasks can stub a dependency behind an interface.
- **Done means:** code, tests, lint passing in CI, and a short note in the PR on anything the next task needs to know.
- **Deployment is out of scope.** This repo ships container images and reference config only. Deployment lives in home-ops, using the `bjw-s-labs/app-template` chart.
- **Spikes** (S-tasks) produce a note in `docs/spikes/<id>.md` with the answer, the evidence and the decision. If the answer changes the design, the note says which section of design.md to update.

## Repo layout

| Folder | Contents |
| --- | --- |
| `proto/` | ConnectRPC service definitions, buf config |
| `backend/` | Go module: `cmd/harness` (modes `api` and `worker`), `internal/...`, `migrations/`, `queries/` |
| `frontend/` | SvelteKit app, static build |
| `agents/generic/` | Python ADK generic chat agent |
| `backend/clickhouse/` | ClickHouse schema and materialized views for usage |
| `examples/agentgateway/` | Reference AgentGateway routes and policies, to copy into home-ops |
| `gitops/` | Agent and team CRD templates, CI checks for homelab-gitops |
| `.github/workflows/` | CI |

## Checkpoints

Development stops at each checkpoint. The tasks listed are merged, the images are deployed from home-ops, and the checks below are run live. The next checkpoint starts only once every check passes. Each checkpoint only needs tasks from itself or earlier ones, so stopping never leaves half a feature.

### Checkpoint 0 · Answers

- **Tasks:** S1, S2, S3, S4, S5, S6
- **Deploy:** nothing from this repo; spike setups in the cluster only.
- **Check:**
    - [ ] Every spike note has a decision.
    - [ ] design.md is updated where a decision changed it.

### Checkpoint 1 · Talk to an agent

- **Tasks:** T01–T12, T14, T15
- **Deploy:** frontend, api and worker images; Postgres; a Keycloak client; the AgentGateway routes from T09.
- **Check:**
    - [ ] Log in with Keycloak; another user sees none of your chats.
    - [ ] The picker lists the Kagent agents and teams, with icons; the generic agent is hidden.
    - [ ] A chat with homelab-team streams sub-agent findings live.
    - [ ] Closing the tab mid-run: the run still finishes and shows on return.
    - [ ] History survives a reload and shows on a second device.
    - [ ] Branding config changes the app name, icon and CSS without a rebuild.

### Checkpoint 2 · Chat with models

- **Tasks:** T13, T16, T17
- **Deploy:** the generic agent; token exchange on AgentGateway.
- **Check:**
    - [ ] A model chat with chosen MCP servers runs tools, and the MCP server sees you as the user.
    - [ ] A model or MCP server outside the allowlist is refused.
    - [ ] Changing the model between turns works.
    - [ ] `@agent` at the start of a new chat targets that agent; `@` is not offered later.
    - [ ] An attachment reaches an agent, and attach is disabled for an agent that doesn't accept files.

### Checkpoint 3 · Approvals

- **Tasks:** T18, T19, T20, T21
- **Deploy:** an ntfy topic.
- **Check:**
    - [ ] gitops-fixer asks for approval in a chat, and the Inbox lists it.
    - [ ] Only the chat's owner can approve; an admin can cancel but not approve.
    - [ ] Approving resumes the run; rejecting stops it.
    - [ ] An approval expires after the configured time.
    - [ ] ntfy notifies on approval needed and run failed, and quiet hours hold back the rest.
    - [ ] An approval inside a team run reaches the chat (per S2).

### Checkpoint 4 · Automations

- **Tasks:** T22, T23
- **Deploy:** an Alertmanager webhook receiver pointing at the app.
- **Check:**
    - [ ] A cron automation runs exactly once per schedule, even with two worker replicas.
    - [ ] A real Alertmanager alert starts a run; a request with a bad signature is refused.
    - [ ] Runs land in the Inbox, and their approvals go to the automation's owner.
    - [ ] Test with sample payload works.

### Checkpoint 5 · Your own accounts

- **Tasks:** T24, T25, T26
- **Deploy:** credential injection on AgentGateway; one MCP server set to user credentials.
- **Check:**
    - [ ] Connect GitHub with OAuth, and its tools act as you.
    - [ ] A user without a token gets the Connect prompt in the chat.
    - [ ] A revoked token shows as Expired.
    - [ ] No API response, log or trace contains a token.

### Checkpoint 6 · Agents and teams from the app

- **Tasks:** T27, T28, T29
- **Deploy:** the backend's GitHub App; the CI workflow in homelab-gitops.
- **Check:**
    - [ ] New agent opens a PR whose YAML matches the preview, and CI validates it.
    - [ ] After merge and Flux, the agent turns from "PR open" to ready and can be chatted with.
    - [ ] New team works the same way; a team as a member is rejected by CI.
    - [ ] Editing and deleting open PRs.

### Checkpoint 7 · Usage, limits and access

- **Tasks:** T30, T31, T32, T33, T34
- **Deploy:** ClickHouse schema; the rate-limit service and budget policy on AgentGateway.
- **Check:**
    - [ ] A chat's tokens show in Usage by model and agent, including team member calls.
    - [ ] A user over budget gets "budget reached".
    - [ ] The Access tab matches what the gateway actually allows for two users with different roles.
    - [ ] Settings save and apply.

### Checkpoint 8 · Voice, sharing and mobile

- **Tasks:** T35–T41
- **Deploy:** speech routes on AgentGateway; VAPID keys; Pushover and SMTP settings.
- **Check:**
    - [ ] Dictation, voice mode and read aloud work through AgentGateway.
    - [ ] A share link shows the snapshot to a signed-in user and stops working when revoked.
    - [ ] Installed as a PWA on Android and iOS, with Web Push approvals working.
    - [ ] Phone and tablet layouts match the mockups.
    - [ ] Someone else deploys a fresh environment from the operator guide alone.

## Dependency graph

```mermaid
flowchart LR
  T01 --> T02
  T01 --> T03
  T02 & T03 --> T04
  T04 --> T05
  T04 --> T06
  T02 --> T07
  T01 --> T08
  S1 --> T09
  S1 & T05 --> T10
  T10 --> T11
  S4 & T10 --> T12
  T11 --> T13
  T07 & T11 --> T14
  T14 --> T15
  S1 & S5 & T09 --> T16
  S5 & T11 & T16 --> T17
  S2 & S3 & T11 & T19 --> T18
  T04 --> T19
  T19 --> T20
  T14 & T18 --> T21
  T18 & T19 --> T22
  T07 & T22 --> T23
  T05 --> T24
  S6 & T24 --> T25
  T07 & T24 --> T26
  S4 --> T27
  T10 & T27 --> T28
  T07 & T28 --> T29
  T04 & T16 --> T30
  T09 & T30 --> T31
  T05 & T09 --> T32
  T07 & T31 & T32 & T34 --> T33
  T05 --> T34
  T09 & T11 & T14 --> T35
  T11 & T14 --> T36
  T20 & T38 --> T37
  T06 & T07 --> T38
  T21 & T23 & T26 & T29 & T33 --> T39
  T37 & T38 --> T40
  T39 --> T41
```

## Waves

Tasks in the same wave can run in parallel once the previous waves are merged.

| Wave | Tasks |
| --- | --- |
| 1 | S1, S2, S3, S4, S5, S6, T01 |
| 2 | T02, T03, T08, T09, T27 |
| 3 | T04, T07, T16 |
| 4 | T05, T06, T19, T30 |
| 5 | T10, T20, T24, T31, T32, T34, T38 |
| 6 | T11, T12, T25, T26, T28, T33, T37 |
| 7 | T13, T14, T17, T18, T29, T40 |
| 8 | T15, T21, T22, T35, T36 |
| 9 | T23 |
| 10 | T39 |
| 11 | T41 |

---

## Spikes (wave 1)

These answer the design doc's open questions. They need a cluster with Kagent, AgentGateway and Keycloak, not this repo's code.

### S1 · A2A version and streaming through AgentGateway

- **Depends on:** nothing
- **Question:** Which A2A version does the deployed Kagent release speak, and does `a2a-go` (v2, A2A v1.0) talk to it through AgentGateway?
- **Done when:** a small Go program in `docs/spikes/s1/` resolves an agent card and completes one streaming message round trip through AgentGateway; the note records the versions and any adapter needed.
- **Status:** Done — [spike findings](spikes/s1.md).

### S2 · Approvals inside teams

- **Depends on:** nothing
- **Question:** When a member agent called as a tool enters `input-required`, does that state reach the client through the team lead?
- **Done when:** the note shows the observed task states for a two-agent team, and picks either "propagates" or "lead asks itself" as the v1 approach.
- **Status:** Done — [spike findings](spikes/s2.md).

### S3 · Approval for individual tools

- **Depends on:** nothing
- **Question:** Can an Agent CRD require approval for specific tools? If not, can AgentGateway enforce it per MCP tool?
- **Done when:** the note names the mechanism v1 uses, with a working example.
- **Status:** Done — [spike findings](spikes/s3.md).

### S4 · Agent CRD and agent card fields

- **Depends on:** nothing
- **Question:** Can the Agent CRD set the card's `iconUrl`? How do agent-as-tool members appear in a team's CRD? Which labels or annotations are free to use?
- **Done when:** the note has an example agent CRD and team CRD with every field the app needs, ready for T27's templates.
- **Status:** Done — [spike findings](spikes/s4.md).

### S5 · Token exchange

- **Depends on:** nothing
- **Question:** Does the Keycloak version support RFC 8693 delegation with an `act` claim, and how is AgentGateway configured to exchange tokens on A2A and MCP routes?
- **Done when:** a user token is exchanged and a downstream MCP echo server sees the user as subject and the agent as actor.
- **Status:** Done — [spike findings](spikes/s5.md).

### S6 · Per-user credential injection

- **Depends on:** nothing
- **Question:** Which AgentGateway hook can add a per-user upstream token to an MCP call: an external auth service that sets headers, or native token exchange for OAuth servers?
- **Done when:** a stub service returns a header per user and an MCP echo server receives it; the note gives the config.
- **Status:** Done — [spike findings](spikes/s6.md).

---

## Foundations

### T01 · Repo scaffold and CI

- **Depends on:** nothing
- **Owns:** repo root, `.github/workflows/`, empty `backend/`, `frontend/`, `agents/generic/`, `proto/`
- **Scope:** Go module, SvelteKit app created with `adapter-static`, Python project (uv), a Taskfile or Makefile with `lint`, `test`, `build` per area, formatters and linters (golangci-lint, eslint and prettier, ruff), and CI running them on every PR.
- **Done when:** CI is green on an empty build in all four areas, and `CONTRIBUTING.md` documents the commands and the rules above.

### T02 · API contract and code generation

- **Depends on:** T01
- **Owns:** `proto/`
- **Scope:** buf config and the first version of the ConnectRPC services: `ConfigService`, `ChatService` (create, list, get, send, stream updates), `AgentService`, `InboxService`, `AutomationService`, `ProfileService` (settings, usage, access), `ConnectedAppService`, `ShareService`. Generate Go and TypeScript clients in CI.
- **Done when:** both generated clients build, and every screen in the mockups maps to at least one RPC (listed in `proto/README.md`).

### T03 · Database schema

- **Depends on:** T01
- **Owns:** `backend/migrations/`, `backend/queries/`
- **Scope:** goose migrations for every table in the design doc's data model, sqlc config and basic CRUD queries, plus the River tables.
- **Done when:** migrations apply to an empty Postgres and roll back cleanly in CI, and sqlc generates code.

### T04 · Backend core

- **Depends on:** T02, T03
- **Owns:** `backend/cmd/`, `backend/internal/server/`, `backend/internal/config/`, `backend/internal/telemetry/`
- **Scope:** one binary with `api` and `worker` modes; config from env and file; HTTP server mounting the ConnectRPC handlers (unimplemented stubs); health and readiness endpoints; structured logging; OpenTelemetry tracing setup; Postgres pool; `X-Accel-Buffering: no` on streams.
- **Done when:** both modes start against a test database and the health checks pass in CI.

### T05 · Login and sessions

- **Depends on:** T04
- **Owns:** `backend/internal/auth/`
- **Scope:** OIDC login with Keycloak as a backend-for-frontend: login, callback, logout, refresh; server-side sessions in Postgres; `HttpOnly`, `SameSite=Strict` cookie; middleware that puts the user and their access token on the request context; user row created on first login.
- **Done when:** an integration test against a Keycloak container logs in, calls an authenticated RPC, refreshes and logs out.

### T06 · Branding and config endpoint

- **Depends on:** T04
- **Owns:** `backend/internal/branding/`
- **Scope:** `/api/config` (app name, OIDC info, feature flags), `/branding/custom.css`, a generated `manifest.webmanifest` and icons, all from a mounted config folder.
- **Done when:** changing the config folder changes the name, icon, CSS and manifest without rebuilding the frontend.

### T07 · Frontend shell

- **Depends on:** T02
- **Owns:** `frontend/src/lib/` (layout, theme, client), `frontend/src/routes/+layout*`
- **Mockups:** all; especially Home and the sidebar.
- **Scope:** SPA mode with fallback; routes for every screen (empty pages); design tokens as CSS variables taken from the mockups; the sidebar (New chat, Inbox, Automations, Agents, chat history placeholder, profile link); responsive layout (sidebar on desktop and tablet landscape, slide-in menu below 1024 px); ConnectRPC client wiring; auth guard redirecting to login; branding loaded from `/api/config`.
- **Done when:** every route renders with the shell at desktop, tablet and phone widths, matching the mockups' structure.

### T08 · Container images

- **Depends on:** T01
- **Owns:** Dockerfiles, image build workflow
- **Scope:** images for the frontend (nginx-unprivileged, SPA fallback, long cache headers for hashed assets), the backend (one image, `api` and `worker` modes) and the generic agent; multi-arch builds; tags per commit and release. Everything configurable through env vars and mounted files, so the app-template chart can run it.
- **Done when:** all three images build in CI and push to the registry on main.

### T09 · AgentGateway reference config

- **Depends on:** S1
- **Owns:** `examples/agentgateway/`
- **Scope:** No A2A route exists today. Add the `AgentgatewayBackend` (`a2a`), a route on the `a2a` listener for `/agents/`, NetworkPolicy access from gateway pods to the Kagent controller on 8083, an A2A authorization rule per agent, and `requestTimeout` for long streams. Add model, speech, and MCP routes and JWT validation against Keycloak. Every MCP/A2A backend the agents call uses `backend.auth.passthrough: {}` and authorization on `jwt.azp` / `jwt.act.sub`; user-mode MCP backends use the `extAuth` policy from these examples, agent-mode backends do not. Token exchange is agent-side (T16); budgets are added by T31.
- **Done when:** a curl for an agent card and a streaming message through `a2a-gw` succeeds, as do curls through the other route types.

---

## Chat

### T10 · A2A client and agent catalog

- **Depends on:** S1, T05
- **Owns:** `backend/internal/a2a/`, `backend/internal/agents/catalog`
- **Scope:** list agents and teams from Agent resources and their cards through AgentGateway; build clients from the gateway URL, send `A2A-Version: 1.0`, map `TASK_STATE_*`, read replies from artifact updates, and hide the generic agent by label. Cards have no `iconUrl` and advertise fixed text-only input modes (S4); read icons from the `harness.mirceanton.com/icon-url` annotation. Send each user's token with the agent-client audience required by Keycloak. Add the push-notification webhook endpoint, persist task states, and map each chat to a `contextId`.
- **Done when:** integration tests against a stub A2A server cover streaming, a long task finished by push notification, and reconnecting after a backend restart.

### T11 · Chats API

- **Depends on:** T10
- **Owns:** `backend/internal/chats/`
- **Scope:** create a chat with a target (model config or agent), list chats grouped by Today, Yesterday, This week and Earlier with a filter, get a chat, send a message, and stream updates to the frontend. Keep `(user, contextId, taskId)` and reject IDs not issued to that user. Treat an `INPUT_REQUIRED` task snapshot as a pause event; it is not a final status update. The target locks after the first message, and a leading `@agent` in a new chat's first message sets the target. Users see only their own chats.
- **Done when:** tests cover target locking, `@` parsing, ownership checks and streaming updates.

### T12 · Agent icons

- **Depends on:** T10, S4
- **Owns:** `backend/internal/agents/icons`
- **Scope:** `/api/agents/{name}/icon`, using the `harness.mirceanton.com/icon-url` CRD annotation, else generated initials on a colour derived from the name; cached. Do not read the card for icons.
- **Done when:** all three sources are tested, and an agent that is down still gets an icon.

### T13 · Attachments

- **Depends on:** T11
- **Owns:** `backend/internal/attachments/`
- **Scope:** upload to S3; pass to agents as `FilePart` (presigned URL, or inline bytes under a size limit); enable or disable attach from the target agent card's input modes; show files removed by S3 lifecycle rules as expired.
- **Done when:** tests cover upload, both delivery modes, rejection by input mode, and the expired state.

### T14 · Chat view and history sidebar

- **Depends on:** T07, T11
- **Owns:** `frontend/src/routes/chat/`, `frontend/src/lib/chat/`
- **Mockups:** Chat with a model, Chat with an agent, Home.
- **Scope:** render user and agent messages, sub-agent findings, expandable tool calls, attachments and an approval-card placeholder; live streaming; the history sidebar grouped by day with agent icons, the filter and the approval dot.
- **Done when:** a component test streams a mocked conversation and the views match the mockups.

### T15 · Composer and pickers

- **Depends on:** T14
- **Owns:** `frontend/src/lib/composer/`
- **Mockups:** Home, Chat with a model, Phone model and agent sheet.
- **Scope:** composer with attach, the target picker (models, then agents and teams), the MCP picker (model chats only), `@` suggestions only in a new chat's first message, dictate and voice buttons (wired by T35); bottom sheets on phone.
- **Done when:** component tests cover picker states, `@` only at the start, and the target lock.

---

## Generic chat

### T16 · Generic chat agent

- **Depends on:** S1, S5, T09
- **Owns:** `agents/generic/`, the token exchange part of `examples/agentgateway/`
- **Scope:** a Python ADK agent registered as a custom Kagent agent; reads model, MCP servers and system prompt from A2A message metadata; builds the model client and MCP toolsets through AgentGateway per request; enforces the allowlist. Exchange the original user token at Keycloak as this agent's client and send the exchanged token (`sub` = user, `azp` = agent, `act.sub` = agent) to gateway backends; never exchange a token that already has `act`. Map MCP HTTP 403 with `x-harness-error: not_connected` to `{code: not_connected, server, connect_url}` and surface upstream 401s as `upstream_unauthorized`. Add an Agent CRD label that hides the generic agent from the catalog.
- **Done when:** tests cover per-request config, allowlist rejection and token forwarding; an echo MCP behind the gateway sees `sub` = user and `act.sub` = the generic agent; it chats end to end in the cluster.

### T17 · Generic chat in the backend

- **Depends on:** T11, T16, S5
- **Owns:** `backend/internal/chats/generic`
- **Scope:** list allowlisted models and MCP servers; send model chats to the generic agent with config in metadata and a user token whose `aud` contains the agent clients (login-client audience mapper); allow changing the model and MCP servers between turns; refuse the generic agent as an automation target.
- **Done when:** tests cover the metadata sent, mid-chat model changes and the automation refusal.

---

## Approvals, notifications and Inbox

### T18 · Approvals

- **Depends on:** T11, T19, S2, S3
- **Owns:** `backend/internal/approvals/`
- **Scope:** create approvals from `input-required` tasks carrying `tool_approval_request` or `ask_user_request`; request the HITL extension in `A2A-Extensions` on every A2A message. Team pauses arrive on the lead's task as ordinary `tool_approval_request` payloads: do not require a `nested` block, but keep optional parsing for forward compatibility. Name the member from the team model / `transfer_to_agent` artifact. Store the lead task and context IDs; send `tool_approval_response` on the lead task, echoing the request's `tools[].id`, or answer with `ask_user_response`. Approve or reject by the owner only (admins may cancel); handle `-32004` for an already-decided task; expire after a configurable time (default 24 hours) by sending `approved: false` as a River job; write the audit log.
- **Done when:** tests cover owner-only decisions, admin cancel, expiry and resuming the task.

### T19 · Worker framework

- **Depends on:** T04
- **Owns:** `backend/internal/worker/`
- **Scope:** River client, job registration, periodic jobs, single execution across replicas, retries, graceful shutdown.
- **Done when:** a test runs a periodic job once across two worker instances.

### T20 · Notifications and ntfy

- **Depends on:** T19
- **Owns:** `backend/internal/notify/`
- **Scope:** a channel interface; the ntfy channel; events (approval needed, run failed, run finished, PR merged, weekly summary); routing by the user's event-by-channel settings and quiet hours (approvals and failures still go through); a test-send RPC.
- **Done when:** tests cover routing, quiet hours and ntfy delivery to a test server.

### T21 · Inbox and approval cards

- **Depends on:** T14, T18
- **Owns:** `frontend/src/routes/inbox/`, `frontend/src/lib/approvals/`
- **Mockups:** Inbox, Chat with an agent, Phone Inbox, Phone chat with approval.
- **Scope:** Inbox with waiting approvals first, then recent runs with filters; approval cards inline in chats with Approve, View diff and Reject; the history dot for waiting chats.
- **Done when:** component tests cover approve, reject and an expired approval.

---

## Automations

### T22 · Automations backend

- **Depends on:** T18, T19
- **Owns:** `backend/internal/automations/`
- **Scope:** create, update, pause and delete; cron triggers as River periodic jobs; webhook endpoint with HMAC verification; prompt templates filled from the payload; each run creates a chat with a fresh `contextId`; continuity summary when enabled; read-only or approval policy; runs use the owner's identity; test with a sample payload; specialized agents and teams only.
- **Done when:** tests cover cron firing once, webhook signature checks, templating, the policy and the test run.

### T23 · Automations UI

- **Depends on:** T07, T22
- **Owns:** `frontend/src/routes/automations/`
- **Mockups:** Automations.
- **Scope:** list with status and last run; editor with schedule or webhook, webhook URL and secret rotation, target picker, prompt template, policy and notifications; test with sample payload.
- **Done when:** component tests cover create and edit for both trigger types.

---

## User credentials

### T24 · Credential store and connected apps API

- **Depends on:** T05
- **Owns:** `backend/internal/credentials/`
- **Scope:** encrypted token storage (envelope encryption with a key from a Kubernetes secret, with OpenBao as an option); add, test, replace and remove; OAuth flow for apps that support it; Connected, Expired and Not connected states; tokens can be replaced but never read back through the API; audit log entries.
- **Done when:** tests cover encryption at rest, the OAuth flow against a mock provider, and that no RPC returns a token.

### T25 · Credential injection for AgentGateway

- **Depends on:** T24, S6
- **Owns:** `backend/internal/credentials/inject`, the injection part of `examples/agentgateway/`
- **Scope:** implement `POST /check/{server}` for the service AgentGateway calls on MCP requests (per S6 and the T09 method correction); validate the shared secret, look up the token by user and MCP server, honor the response-driven cache TTL, and return the not-connected 403 body when needed. Read each MCP server's credential mode (agent or user) from Git-managed config. Mark tokens Expired from reported upstream 401s and Test calls; the hook cannot see upstream 401s itself.
- **Done when:** in the cluster, an MCP echo server receives the user's token, and a user without one gets the not-connected error. A store outage returns 500 and never forwards a call without a credential.

### T26 · Connected apps UI

- **Depends on:** T07, T24
- **Owns:** `frontend/src/routes/profile/apps/`, the Connect prompt in `frontend/src/lib/chat/`
- **Mockups:** Profile, Connected apps.
- **Scope:** the tab with the four states and actions; the add-token form; the OAuth connect flow; a Connect prompt in chats.
- **Done when:** component tests cover every state.

---

## Agents and teams

### T27 · CRD templates and GitOps checks

- **Depends on:** S4
- **Owns:** `gitops/`
- **Scope:** templates for the full agent bundle as plain objects in one flat directory, `agents/<name>/` (teams in `teams/<name>/`), plus the directory's `kustomization.yaml` (`namespace: ai-agents`); the gitops repo has a single Flux Kustomization, so there is **no per-agent `app.ks.yaml`**: Agent, Harness, WorkerPool, ModelConfig, RemoteMCPServers, prompt ConfigMap, worker ServiceAccount, credential-provider RBAC, Keycloak client and role mappings, token generator and ExternalSecret. Stamp `kind`, `icon-url` (when given) and `team-members` annotations. Render team members as native `subAgent` bindings, one level deep, using a shared `AgentTemplate` per member role; split bindings by approval class and set `requireApproval: true` for approval-gated tools. Follow the Password-generator / ExternalSecret OIDC chain, stamp `external-secrets.io/type: webhook` on its secret, and mark identity/token objects `kustomize.toolkit.fluxcd.io/prune: disabled`. Re-sync tokens after Keycloak CRs are Ready; do not emit git/bucket skills. A reusable GitHub workflow validates against Kagent CRD schemas, checks member, MCP server, tool and credential references, and enforces the layout (no Flux Kustomization or `app.ks.yaml` in agent directories; every directory listed in its aggregator and its own `kustomization.yaml` lists all its files).
- **Done when:** the workflow passes on valid examples and fails on each invalid case with a clear message.

### T28 · Agents and teams API

- **Depends on:** T10, T27
- **Owns:** `backend/internal/agents/` (except catalog and icons), `backend/internal/github/`
- **Scope:** list teams and agents with identity, tools and membership from CRD annotations; read model from ModelConfig and description from the CRD, using the card only for capabilities and protocol version (not icons). Catalog MCP servers and tools from the cluster; render the YAML preview; open, edit and delete PRs with the backend's own GitHub App (writes only `agents/<name>/**`, `teams/<name>/**` and the two aggregators); track PR state until `Ready=True` and `observedGeneration` matches, surfacing `ResolvedRefs` messages in the PR-open card tooltip.
- **Done when:** tests cover YAML rendering, PR creation against a mock GitHub API and the pending-to-ready transition.

### T29 · Agents, New agent and New team UI

- **Depends on:** T07, T28
- **Owns:** `frontend/src/routes/agents/`
- **Mockups:** Agents, New agent, New team.
- **Scope:** Agents page with teams first and the PR-open state; New agent form with tool selection per MCP server; New team form with member selection; Preview YAML; open PR.
- **Done when:** component tests cover both forms and the pending state.

---

## Usage, limits, access and settings

### T30 · Telemetry to ClickHouse

- **Depends on:** T04, T16
- **Owns:** `backend/internal/telemetry/usage`, `backend/clickhouse/`
- **Scope:** pass user, chat, agent and model through backend, worker and generic agent (headers or W3C baggage); ClickHouse schema and materialized views by day, user, model and agent; a model price table in config.
- **Done when:** a chat in the cluster shows up in the rollups with the right user, agent, model and token counts.

### T31 · Usage API and budgets

- **Depends on:** T30, T09, S8
- **Owns:** `backend/internal/usage/`, the budget part of `examples/agentgateway/`, the identity changes of [S8](spikes/s8.md)
- **Scope:** usage RPCs for totals, the daily activity grid, by model, by agent and most used agent (T30); per-user token budgets in AgentGateway (2M tokens a day and 30M a month per user, admins included, per-user overrides) with a rate-limit service keyed on `jwt.sub`; every model call carries the initiating user's token: Kagent agents use `ModelConfig.tokenPassthrough` and teams are native `subAgent` handoff teams (the renderer emits both; CI rejects a passthrough ModelConfig whose `baseUrl` is not the gateway). Harness side: user tokens refresh with headroom (`HARNESS_TOKEN_MIN_REMAINING`, 10m), turns are capped (`HARNESS_A2A_MAX_RUN_DURATION`, 8m), a 401 mid-turn is "session expired" and a 429 is "budget reached" only when its body names the budget (or it is empty with `x-ratelimit-remaining: 0`; the gateway's advisory headers alone never decide), else "model busy", and Access flags an agent whose model role the caller lacks.
- **Done when:** tests cover the queries and the renderer, and a user over budget gets the message in the cluster.

### T32 · Access API

- **Depends on:** T05, T09
- **Owns:** `backend/internal/access/`
- **Scope:** list the models, MCP servers, and agents and teams a user can use, computed from the AgentGateway policies and the user's Keycloak roles, with the granting role.
- **Done when:** tests over sample policies and roles match what the gateway allows.

### T33 · Profile UI

- **Depends on:** T07, T31, T32, T34
- **Owns:** `frontend/src/routes/profile/` (except apps)
- **Mockups:** Profile Usage, Settings, Access tabs.
- **Scope:** Usage tab (KPIs, yearly activity grid, by model, by agent, most used agent); Settings tab (appearance, chat and voice, notifications with event matrix and quiet hours); Access tab with sub-tabs.
- **Done when:** component tests cover each tab with mocked data.

### T34 · User settings API

- **Depends on:** T05
- **Owns:** `backend/internal/settings/`
- **Scope:** appearance, default model, dictation language and voice, read-aloud, notification channels, event matrix and quiet hours.
- **Done when:** tests cover saving and loading each setting.

---

## Voice, sharing and remaining notifications

### T35 · Voice

- **Depends on:** T11, T09, T14
- **Owns:** `backend/internal/voice/`, `frontend/src/lib/voice/`
- **Scope:** backend proxy to AgentGateway's transcription and speech routes; dictation into the composer; voice mode; read aloud with playback started by a tap.
- **Done when:** in the cluster, dictation fills the composer and a reply is read aloud.

### T36 · Sharing

- **Depends on:** T11, T14
- **Owns:** `backend/internal/shares/`, `frontend/src/routes/share/`
- **Scope:** snapshot at share time; revocable link; signed-in viewers only; pending approvals, tool details and attachments left out unless included; a read-only viewer page.
- **Done when:** tests cover revocation, the sign-in requirement and the exclusions.

### T37 · Pushover, email and Web Push

- **Depends on:** T20, T38
- **Owns:** `backend/internal/notify/` (new channels), the push handler in the service worker
- **Scope:** Pushover and SMTP channels; Web Push with VAPID keys, subscription storage, notifications that open the right chat, Approve and Reject actions where supported.
- **Done when:** each channel delivers to a test endpoint, and a push action approves an approval in a browser test.

---

## PWA and mobile

### T38 · PWA

- **Depends on:** T07, T06
- **Owns:** `frontend/` PWA config and service worker
- **Scope:** `@vite-pwa/sveltekit`; cache the app shell only, never `/api`; offline state; manifest and icons from the backend (T06); Add to Home Screen hint for iOS push; Android share target into a new chat.
- **Done when:** Lighthouse PWA checks pass and `/api` is never served from cache.

### T39 · Phone and tablet polish

- **Depends on:** T21, T23, T26, T29, T33
- **Owns:** responsive styles across `frontend/`
- **Mockups:** all Phone and Tablet screens.
- **Scope:** slide-in menu, bottom sheets, composer pinned above the keyboard with safe areas, 44 px tap targets, tablet portrait and landscape layouts.
- **Done when:** Playwright screenshots at phone, tablet portrait and tablet landscape sizes match the mockups' structure.

### T40 · iOS verification

- **Depends on:** T38, T37
- **Owns:** `docs/spikes/s7.md`
- **Scope:** on a real iPhone: install to Home Screen, Keycloak login in standalone mode, Web Push, mic access.
- **Done when:** the note records each result and any fix applied.

---

## Wrap-up

### T41 · Operator guide

- **Depends on:** T39
- **Owns:** `docs/operations.md`
- **Scope:** the images and their env vars and mounted files, an example `app-template` values file, configuring AgentGateway and Keycloak, branding, adding MCP servers with a credential mode, backups and retention.
- **Done when:** someone can deploy a fresh environment following only the guide.

---

## Optional, after v1

Not part of v1 and not in the graph or waves. Pick it up only once everything above is done.

### O1 · End-to-end tests

- **Depends on:** T39
- **Owns:** `e2e/`
- **Scope:** Playwright tests against a deployed environment: login; model chat; agent chat with an approval; webhook automation run; connected app; share link; new agent PR (mock GitHub).
- **Done when:** the suite runs against a test environment.

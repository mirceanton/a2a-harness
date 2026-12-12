# Homelab agent harness: design doc

Dec 11, 2026 · @Mircea

## Summary

harness is a multi-user web app, installable as a PWA, for chatting with models and with specialized Kagent agents and teams through AgentGateway. It adds approvals, scheduled and webhook-triggered runs, per-user credentials and usage. Everything in this doc ships in v1, the working prototype. The UI is locked in the mockups in [`mockups/`](../mockups/).

**Goals**

- One chat app for both models (a generic chat with a model and MCP picker) and agents or teams (over A2A).
- Agents do real homelab work safely: changes wait for the owner's approval, and agent definitions change only through Git pull requests.
- Automations: cron schedules and webhooks start agent runs, and results land in an Inbox.
- Multi-user with Keycloak: each user sees only their own chats, and access comes from Keycloak roles.
- Works on desktop, tablet and phone.

**Non-goals for v1**

- Teams of teams: team members are always specialized agents.
- Bringing an agent in partway through a chat: the target is chosen when a chat starts.
- Automations that target the generic chat agent.
- Orchestration inside the app: the app never runs a model itself.
- Changing agents, teams or permissions anywhere but Git.

## Architecture

The app never calls a model or a tool directly. The backend and worker speak A2A and speech to AgentGateway, which authorizes each call, adds user credentials and records usage on the way to agents, models and MCP servers.

![Architecture: app, AgentGateway and Kagent](architecture.png)

Agents call models, MCP servers and member agents back through the same gateway, so identity, budgets and traces apply on every hop.

## Components

The app is a thin frontend, a Go backend and worker, and one custom agent. Everything else already exists in the cluster.

| Component | Built with | Responsibility |
| --- | --- | --- |
| Frontend | SvelteKit static build on nginx | UI and PWA shell. Talks only to the backend, on the same origin. |
| Backend API | Go | Keycloak login (backend-for-frontend), chats, A2A client, attachments, sharing, branding, connected apps, pull requests for agents and teams. |
| Worker | Same Go binary, worker mode | Cron and webhook runs, consuming A2A streams and push notifications, approval expiry, notifications. |
| Generic chat agent | Python, Google ADK, a custom (BYO) Kagent agent | Builds the model and MCP tools for each request from A2A metadata. Acts as the user. |
| Specialized agents and teams | Kagent Agent CRDs in Git | Act with their own credentials. A team lead delegates to member agents through native `subAgent` bindings. ([S2](spikes/s2.md), [S4](spikes/s4.md)) |
| AgentGateway | Existing | Routes A2A, MCP, model and speech traffic. Validates JWTs, authorizes on user and agent claims, forwards the caller's token, enforces budgets and emits traces. Agents exchange tokens; the gateway does not. ([S5](spikes/s5.md)) |
| Credential store | Backend module or small service | Holds users' upstream app tokens, encrypted. Only AgentGateway reads them. |
| Postgres | CloudNativePG | All app state: chats, runs, approvals, automations, audit log. |
| S3-compatible storage | Optional | Attachments, with retention set by storage lifecycle rules at deploy time. |
| ClickHouse | Existing | Traces from every component; source for usage reporting. |
| Keycloak | Existing | Users, roles, OIDC login, token exchange. |
| GitHub and Flux | Existing | Source of truth for agents, teams, MCP servers and policies. |

## Chats and targets

Every chat has one target, fixed when the chat starts: a model (served by the generic chat agent) or a specialized agent or team.

- **Choosing the target.** Use the picker in the composer (models first, then agents and teams), or type `@agent` at the start of the first message in a new chat. Once the first message is sent, the target is locked and `@` is no longer offered.
- **Model chats.** The model and the set of MCP servers can be changed between turns, from the composer. Only allowlisted models and MCP servers appear.
- **Agent chats.** No model or MCP picker; the agent brings its own. Agent findings, sub-agent calls and approval requests render inline from A2A task and status events.
- **A2A mapping.** One chat maps to one A2A `contextId`; each turn is a new task in that context. Reply text arrives as artifact updates; the final `Task` carries the full artifact. The backend stores the messages it shows; Kagent keeps the agent's own memory and task state. ([S1](spikes/s1.md))
- **Streaming.** The backend consumes the A2A stream and streams updates to the frontend. Reconnect with `GetTask` followed by `SubscribeToTask`: the snapshot replaces the backend's projection because events are not replayed. Push callbacks carry status, not artifacts, and must be public HTTPS unless Kagent's `push.allowHttp` and `allowPrivateNetworks` are enabled. ([S1](spikes/s1.md))
- **History.** The sidebar lists all of a user's chats grouped by Today, Yesterday, This week and Earlier, each with the target's icon. A filter narrows it to model chats or one agent. An amber dot marks a chat waiting for approval.
- **Agent icons.** Taken from the `harness.mirceanton.com/icon-url` annotation on the Agent CRD, else generated initials on a colour derived from the name. Kagent v1alpha3 cards have no `iconUrl`; the card is not consulted for icons. The backend serves and caches them at `/api/agents/{name}/icon`. ([S4](spikes/s4.md))

## Agents, teams and the GitOps flow

Agents and teams are Kagent Agent CRDs in the `homelab-gitops` repo, which stays the single source of truth for agents, their cards and their permissions. The app never changes the cluster directly.

- **Teams.** A team is a lead Agent with members bound as native `subAgent` tools, one level deep. Each member is an AgentTemplate compiled into the lead's runtime that keeps the member's own ModelConfig, prompt, tool allowlist, approval flags and RemoteMCPServers (with their `headersFrom` credentials); the lead holds no identity of its own. Model calls of the whole tree carry the caller's token ([S8](spikes/s8.md)). On Kagent 1.0.2 a `subAgent` is a **handoff** (`transfer_to_agent`): the lead transfers the conversation to one member, who answers the user directly and may transfer back, so a lead cannot run members in parallel or merge their answers (that needs `isolation: Session`, Kagent 1.1). S4 first found controller-MCP `invoke_agent` delegation, but S2's later live verification showed that approval pauses propagate through native `subAgent` bindings; controller-MCP delegation does not propagate them and must not be used for approval-gated members. ([S2](spikes/s2.md), [S4](spikes/s4.md))
- **New agent form.** Name, icon (becomes the `harness.mirceanton.com/icon-url` annotation on the Agent CRD), model, description (published in the agent card), instructions, MCP servers and individual tools, and a credential reference. Tools needing approval are rendered in a separate MCP binding with `requireApproval: true`. Only credentials that already exist in Git can be chosen; new secrets go in with SOPS. ([S3](spikes/s3.md), [S4](spikes/s4.md))
- **New team form.** Name, description, lead model, members, how the lead works (parallel or one at a time) and extra instructions for the lead.
- **Pull requests.** The backend renders the full agent bundle (Agent, Harness, WorkerPool, ModelConfig, RemoteMCPServers, prompt ConfigMap, worker ServiceAccount, credential-provider RBAC, Keycloak client and role mappings, token generator and ExternalSecret; about 15 objects) from a template and opens a PR with its own GitHub App, which may only write `agents/<name>/`, `teams/<name>/` and the two aggregator files that list them. The gitops repo has one Flux Kustomization for everything (plain CRDs applied together, `wait: false`, following `main`); an agent is a flat directory of objects plus a `kustomize` config, with no per-agent Flux Kustomization, and the harness tracks each Agent's readiness itself. Deleting a directory makes Flux prune its objects, except the prune-disabled identity and token objects (see [gitops/README.md](../gitops/README.md)). Preview YAML shows the exact files first. Editing and deleting are PRs too. ([S4](spikes/s4.md))
- **CRD metadata conventions.** The templates use `harness.mirceanton.com/kind`, `icon-url`, `team-members`, `hidden-from-catalog` and optional `pr` annotations, plus the `app.kubernetes.io/part-of: harness` label. The catalog reads kind, icon, team membership and hidden status from these annotations; it reads the model from ModelConfig. ([S4](spikes/s4.md))
- **CI checks on every PR.** Validate against the Kagent CRD schemas (kubeconform); check that members exist and are not teams; check that MCP servers, tools and credential references exist.
- **Status.** The backend stores the PR number. A card shows "PR open" until the Agent's `Ready` condition is True with a matching `observedGeneration`, then becomes a normal agent or team. A GitHub webhook on merge refreshes it sooner. ([S4](spikes/s4.md))
- **Agents page.** Teams first, then specialized agents, each showing its identity, tools and team membership.

## Identity, credentials and access

The user's identity travels with every call, and no agent or model ever holds a user's upstream token.

| Credential | Example | Held by | Acts as |
| --- | --- | --- | --- |
| User identity token | Keycloak JWT | Backend session, exchanged per hop | The user, for authorization |
| Agent credential | TrueNAS read-only key, GitHub App for PRs | Kubernetes secret from Git (SOPS) | The agent |
| User app credential | Personal GitHub (OAuth), Grafana token | Credential store, encrypted; injected by AgentGateway | The user |

- **Login.** OIDC with Keycloak through the backend. Tokens never reach the browser; the session is an `HttpOnly`, `SameSite=Strict` cookie.
- **Identity on every hop.** Kagent runs in insecure auth mode and does not distinguish users; the backend alone enforces per-user chat ownership. The backend calls AgentGateway with the user's token. Kagent agents set `ModelConfig.tokenPassthrough: true`: the caller's bearer, forwarded through the controller to the runtime, is the model API key, so every model call (lead and members) carries the initiating user's `sub`; the agent holds no model credential, and the token goes only to the gateway (CI rejects any other `baseUrl`). The generic agent exchanges the original user token at Keycloak as its own client and presents the exchanged token (`sub` = user, `azp` = agent, plus `act.sub` from a hardcoded-claim mapper) when calling gateway backends. A user token is valid for one turn at most: it is refreshed when less than ten minutes remain, and turns are capped at eight minutes; a token that still expires mid-turn is reported as "session expired, send again" ([S8](spikes/s8.md)). The Kagent UI has no user token and is not supported for chatting with agents. AgentGateway authorizes on `jwt.azp`, `jwt.act.sub` and the user's roles, then forwards the caller's token to the backend. Token exchange is agent-side; Keycloak cannot chain an exchange from a token that already has `act`. Team members are compiled into the lead's runtime through native `subAgent` bindings: they make no separate A2A call, their model calls carry the same user token, and each keeps its own MCP credentials. ([S1](spikes/s1.md), [S2](spikes/s2.md), [S5](spikes/s5.md))
- **Credential mode per MCP server.** Each MCP server declares in Git whether it uses an agent credential or each user's own. For user mode, AgentGateway calls the credential service through a fail-closed external-authorization hook on that MCP server's backend, keyed on the JWT `sub`; the service returns the user's upstream `Authorization` header. The store accepts POST requests. Agent-mode servers use a static agent credential and no hook. ([S6](spikes/s6.md), [T09 correction](../examples/agentgateway/README.md))
- **Not connected yet.** The hook's `403` with `x-harness-error: not_connected` and a JSON body naming the server and connect URL reaches the agent as an HTTP error on the MCP call; the chat shows a Connect prompt that opens Connected apps. ([S6](spikes/s6.md))
- **Connected apps.** A profile tab per user: OAuth where the app supports it, a pasted token otherwise. Test, replace, remove, and an Expired state when the upstream rejects a token. Tokens can be replaced but never viewed again.
- **Access.** Computed by checking the user's Keycloak roles against the same policies AgentGateway enforces, never a separate mapping. The profile shows it read-only, with sub-tabs for models, MCP servers, and agents and teams.

## Ownership, approvals and sharing

Whoever starts a chat or creates an automation owns it, and only the owner can approve what it wants to change.

- **Privacy.** Users see only their own chats, runs and automations.
- **Approvals.** An approval is an A2A task in `input-required` state carrying a `tool_approval_request` from the Kagent HITL extension: tool name, arguments and a hint. The backend requests the extension on every A2A send, renders the card and resumes the same task with a `tool_approval_response`. Agents can also pause with `ask_user_request` questions, answered with `ask_user_response`. No diff is sent; the arguments are the preview. It shows inline in the chat and at the top of the Inbox, and as a notification with Approve and Reject actions where the platform supports them. ([S3](spikes/s3.md))
- **Approvals inside teams.** A member's pause surfaces on the lead's task as an ordinary `tool_approval_request`, with no member identity or `nested` block. The chat names the member from the team model. The owner's response goes to the lead's task, and Kagent routes it to the member. Controller-MCP `invoke_agent` does not propagate pauses. ([S2](spikes/s2.md))
- **Who can approve.** Only the chat's starter or the automation's owner. Admins can cancel a run but never approve one.
- **Expiry.** Kagent waits indefinitely on a pending approval; the harness rejects it after 24 hours by sending `approved: false` (configurable). A resume after a terminal decision returns `-32004 UNSUPPORTED_OPERATION`, so the harness guards against the expiry race. ([S3](spikes/s3.md))
- **Sharing.** A read-only snapshot taken at share time, behind a link the owner can revoke. Viewers must sign in. Pending approvals, tool-call details and attachments stay out unless the owner includes them.
- **Audit.** Approvals, rejections, shares, connected-app changes and agent or team PRs are written to an audit table.

## Automations and Inbox

An automation starts a run on a specialized agent or team, from a schedule or a webhook, and every run is a normal chat owned by the automation's owner.

- **Definition.** Trigger (cron expression, or a webhook URL signed with an HMAC secret), target agent or team, prompt template filled from the webhook payload, policy (read-only, or changes need approval) and notification settings. The generic chat agent can't be a target.
- **Running.** The worker creates a run and its chat, sends the prompt over A2A with a fresh `contextId`, and follows the task to the end. When continuity is on, the previous run's summary goes into the prompt instead of reusing an old context.
- **Single execution.** River jobs in Postgres give each trigger exactly one run, with retries and catch-up after restarts, even with several worker replicas.
- **Identity.** Runs use the owner's identity and the owner's connected-app tokens. The automation form says so.
- **Testing.** "Test with sample payload" runs a webhook automation once without waiting for a real event.
- **Inbox.** Approvals waiting on you first, then recent runs with filters (all, waiting, running, failed). A run moves into the chat history once its owner replies to it.

## Usage, spend limits and observability

AgentGateway enforces limits in real time and ClickHouse reports usage; the app counts nothing itself.

- **Budgets.** Per-user token budgets in AgentGateway, held by a remote rate-limit service keyed on the user's ID from the JWT, with daily or monthly windows and optional per-model limits ([AgentGateway budget docs](https://agentgateway.dev/docs/standalone/latest/documentation/llm/cost-controls/budget-limits/rate-limit/)). Because identity travels on every hop, team and sub-agent calls count against the user who started the chat. When a budget runs out the gateway's rate-limit service returns 429 with a `budget_reached` body and the chat shows "budget reached"; any other 429 (a provider throttling, even with the gateway's advisory `x-ratelimit-*` headers) shows as "model busy".
- **Traces.** The backend, worker, agents and AgentGateway all send OpenTelemetry traces to ClickHouse. Each call carries user, chat, agent and model, passed along as request headers or W3C baggage.
- **Reporting.** Materialized views roll usage up by day, user, model and agent. The profile's Usage tab (totals, yearly activity grid, by model, by agent, most used agent) queries them through the backend.
- **Cost.** A price table per model lives in config; local models cost zero.
- **Debugging.** One trace follows a request from the app through the gateway to the agent and its MCP calls.

## Attachments, voice and notifications

All three go through the backend, so the browser never talks to storage, speech models or notification services directly.

- **Attachments.** Uploaded to the backend and stored in optional S3-compatible storage. Agents receive them as an A2A `FilePart`: a short-lived presigned URL, or inline bytes for small files. Model targets accept files; agent targets accept files only when their card advertises a nonempty input mode other than `text` or `text/plain`. Kagent v1alpha3 cards advertise only `text`. S3 lifecycle rules set retention at deploy time; the database keeps the metadata, and a file S3 has removed shows as expired. ([S4](spikes/s4.md))
- **Voice.** Speech-to-text and text-to-speech run only through AgentGateway's model routes, called by the backend. The composer has dictate and voice mode; replies can be read aloud. Users choose the dictation language and voice in Settings.
- **Notification channels.** ntfy, Pushover, email and Web Push, each with a test button.
- **What notifies.** A per-user matrix of events by channel: approval needed, run failed, run finished, agent or team PR merged, weekly usage summary. Quiet hours let only approvals and failures through.

## PWA, mobile and branding

The frontend is one responsive PWA with three layouts, and its name, icon and styles come from deployment config.

- **PWA.** A web app manifest and a service worker generated by `@vite-pwa/sveltekit`. Only the app shell (JS, CSS, fonts, icons) is cached; `/api` never is, so chats and approvals are always live. Offline shows a clear offline state.
- **Web Push.** VAPID keys on the backend. Notifications open the right chat or Inbox item, with Approve and Reject actions where the platform allows. On iOS, Web Push works only once the app is on the Home Screen, so Settings shows that hint.
- **Share target.** On Android, a screenshot or log can be shared from another app into a new chat.
- **Layouts.** Desktop and tablet landscape keep the sidebar. Tablet portrait and phone move it into a slide-in menu, open the picker as a bottom sheet, and keep the composer pinned above the keyboard. Tap targets are at least 44 px.
- **Branding.** App name, icon and a custom CSS stylesheet are set in deployment config (a ConfigMap), admin-only. The UI is built on CSS variables so overrides stay small. Because the frontend is static, the backend serves `/api/config`, the stylesheet, the manifest and the icons.

## Data model

Postgres holds the app's state; agent memory stays in Kagent and user app tokens stay in the credential store.

| Table | Main fields | Notes |
| --- | --- | --- |
| users | Keycloak subject, username, display name, email, preferences | Created on first login |
| threads | owner, target kind (model or agent), target, model, MCP set, title, origin (chat or automation run), last activity | One per chat |
| messages | thread, author (user, agent or model), content parts, A2A task ID | What the UI shows |
| agent\_contexts | thread, agent, A2A `contextId` | One per chat and its target |
| tasks | A2A task ID, thread, state | Tracks running and waiting tasks |
| approvals | task, owner, requesting agent, state, expires at, decided at | Only the owner can decide |
| automations | owner, trigger (cron or webhook), webhook secret, target, prompt template, policy, notifications | Owned by the creator |
| runs | automation, thread, status, started, finished | One per trigger firing |
| attachments | thread, S3 key, type, size, expired | Bytes live in S3 |
| shares | thread, snapshot, created by, revoked at | Read-only links |
| connected\_apps | user, app, mode (OAuth or token), status, last used | The token itself is in the credential store |
| agent\_requests | kind (agent or team), name, requested by, PR number, state | Tracks PRs until Ready |
| notification\_settings | user, channels, event matrix, quiet hours | Per user |
| audit\_log | actor, action, subject, time | Approvals, shares, credentials, PRs |

## Tech stack and deployment

Go for the backend and worker, a static SvelteKit frontend, and Python only for the generic chat agent.

| Layer | Choice |
| --- | --- |
| Frontend | SvelteKit with `adapter-static` (SPA mode), TypeScript, served by `nginx-unprivileged` |
| API contract | ConnectRPC (protobuf, typed server streaming); TypeScript client generated in CI |
| Backend and worker | Go: `a2a-go` SDK, `go-oidc`, `sqlc` and `goose`, River for jobs |
| Generic chat agent | Python, Google ADK, registered as a custom Kagent agent |
| Database | Postgres via CloudNativePG |
| Object storage | Backblaze B2 via its S3 API ([Checkpoint 2](deploy/checkpoint-2.md)) |
| Telemetry | OpenTelemetry to ClickHouse |
| Notifications | ntfy, Pushover, SMTP, Web Push (VAPID) |
| Delivery | Container images only; deployed from home-ops with the `bjw-s-labs/app-template` chart |

- **Workloads.** Three: frontend (nginx), api and worker (same image, different mode), each scaled on its own. Deploying them is out of scope for this repo.
- **Routing.** One HTTPRoute on one origin: `/api` to the backend, `/` to the frontend. No CORS, and the session cookie stays simple.
- **Streams.** Nothing on the path may buffer streaming responses; the backend sends `X-Accel-Buffering: no`. Kagent push-notification callbacks must be public HTTPS unless `push.allowHttp` and `allowPrivateNetworks` are enabled. ([S1](spikes/s1.md))

## V1 milestones

V1 ships everything in this doc, in nine checkpoints. At each one, development stops: the work so far is deployed and checked live before the next starts. Each checkpoint is a working proof of concept on its own. The tasks and live checks for each are in [tasks.md](tasks.md#checkpoints).

| Checkpoint | What works live |
| --- | --- |
| 0 · Answers | The open questions below are answered by spikes on the cluster. |
| 1 · Talk to an agent | Keycloak login, chatting with Kagent agents and teams, streaming, history, branding. |
| 2 · Chat with models | Generic chat with model and MCP pickers acting as the user, `@agent` at the start, attachments. |
| 3 · Approvals | Approval cards in chats and the Inbox, owner-only decisions, expiry, ntfy. |
| 4 · Automations | Cron and webhook runs, results in the Inbox. |
| 5 · Your own accounts | Connected apps and per-user credential injection. |
| 6 · Agents and teams from the app | New agent and New team forms opening PRs, with CI checks. |
| 7 · Usage, limits and access | Usage from ClickHouse, per-user budgets, Access tab, settings. |
| 8 · Voice, sharing and mobile | Voice, share links, remaining notification channels, PWA, phone and tablet, operator guide. |

## Open questions

None of these block the design, but each should be checked before the milestone that depends on it.

- [x] **A2A version.** Kagent 1.0.1 speaks A2A v1.0 only; `a2a-go/v2` talks to it directly. Streaming, `GetTask`, `SubscribeToTask` and push registration were verified. ([S1](spikes/s1.md))
- [x] **Approvals inside teams.** Native `subAgent` bindings propagate a member's pause to the lead's task; controller-MCP `invoke_agent` does not. ([S2](spikes/s2.md))
- [x] **Per-tool approval.** Kagent MCP bindings support `requireApproval: true`; the HITL extension carries approval and user-question pauses. ([S3](spikes/s3.md))
- [x] **Agent card fields.** Kagent v1alpha3 cards have no `iconUrl`; input modes are fixed to text. The icon comes from the `harness.mirceanton.com/icon-url` annotation. ([S4](spikes/s4.md))
- [x] **Token exchange.** Keycloak Standard Token Exchange V2 works; `sub` is the user, `azp` the agent, and `act` requires a hardcoded-claim mapper per agent client. AgentGateway's exchange replaces the agent with the gateway client, so agents exchange themselves. ([S5](spikes/s5.md))
- [ ] **Credential injection.** Which AgentGateway hook adds a per-user token to MCP calls: an external auth service that can set headers, or native token exchange for OAuth servers. (Milestone 6)
- [ ] **iOS login.** That Keycloak login works in the iOS home-screen app. (Milestone 10)
- [ ] **App name.** "harness" is a placeholder; branding config makes the final name a deploy-time choice.
- [x] **Approval expiry.** Kagent waits indefinitely; the harness sends a rejection after 24 hours by default. ([S3](spikes/s3.md))

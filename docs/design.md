# Homelab agent harness: design doc

**Status: as-built at v0.8.1** (`87548eb`). Original design: December 11, 2026.

## Summary

Harness is a multi-user, installable PWA for chatting with models, specialized Kagent agents and teams through AgentGateway. It provides owner-scoped chats and approvals, cron/webhook automations, Connected apps, usage, sharing and voice. The [mockups](../mockups/README.md) record the UI design; [known limitations](architecture/known-limitations.md) cover gaps in the shipped feature set.

**Goals.** One responsive app for model and agent chat, owner-controlled tool approvals, automation results in the Inbox, Keycloak-based access and agent/team changes reviewed through Git.

**Scope.** The app supports one agent or team target per chat, one level of team members, and automations against specialized agents or teams. It does not host model inference or write agent definitions directly to Kubernetes. The generic agent can change model and selected MCP servers between turns within a model chat.

## Architecture

The browser uses one origin: nginx serves the SPA and `/api` reaches Go. The API and worker share Postgres. Both use the A2A listener for agent workloads; the API uses the audio listener for speech. Models and MCP servers are reached through AgentGateway from agent runtimes; depending on the hop, the gateway validates the initiating person's token or a bot identity. S3 holds attachment bytes, and ClickHouse derives usage from correlated traces. The [component diagram and repository map](architecture/README.md) show how the reference deployment fits together.

### Detailed architecture

- [Identity and authorization](architecture/identity-and-auth.md)
- [Chat and agents](architecture/chat-and-agents.md)
- [Approvals and automations](architecture/approvals-and-automations.md)
- [MCP credentials and Connected apps](architecture/credentials.md)
- [Usage and budgets](architecture/usage-and-budgets.md)
- [Notifications](architecture/notifications.md)
- [Sharing](architecture/sharing.md)
- [Voice](architecture/voice.md)
- [PWA and mobile](architecture/pwa-and-mobile.md)
- [Data model and retention](architecture/data-model.md)
- [Request flows](architecture/request-flows.md)
- [Architecture decisions](architecture/decisions.md)
- [Known limitations](architecture/known-limitations.md)

## Components

| Component                          | Responsibility                                                                                                                                                                               |
| ---------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Frontend                           | Static SvelteKit SPA on nginx; same-origin Connect/HTTP client, PWA shell and browser capture/playback.                                                                                      |
| API                                | OIDC sessions, typed RPC, HTTP boundaries for webhooks, branding, attachments, speech and the internal MCP credential hook. Persists and streams chat events; owns GitHub App PR submission. |
| Worker                             | Same Go executable in worker mode. River jobs for schedules, runs, expiry, notifications, credential rewrap and GitOps status tracking. Shares the A2A tracker implementation with the API.  |
| Generic agent                      | Python/Google ADK custom Kagent runtime. Builds model and MCP clients per model chat turn; exchanges the user's bearer at Keycloak.                                                          |
| Kagent / Substrate                 | Controller, agent conversation/task state, isolated runtimes and egress gateway; teams use native `subAgent` handoffs.                                                                       |
| AgentGateway                       | A2A, LLM, MCP and audio listeners. JWT/CEL policy, upstream routing and credentials, ext-auth, tracing and LLM budget enforcement through Envoy ratelimit/Dragonfly.                         |
| Keycloak, Postgres, S3, ClickHouse | Identity and token exchange; app/job state; optional attachment bytes; telemetry and derived usage.                                                                                          |
| GitHub, Flux, ESO, 1Password       | Review/deploy runtime changes and provision or back up credentials in the reference deployment.                                                                                              |

Sources: [`modules.go`](../backend/internal/modules/modules.go) and [repository ownership](architecture/README.md#architecture).

## Chats and targets

The picker or initial `@agent` selects a target. The target kind locks when the first turn starts. A model chat sends a fresh model/MCP selection to the hidden generic agent; an agent chat uses the selected agent's runtime config. Each chat binds one A2A context, and new turns create tasks. The tracker persists normalized artifact, status and tool events, so the browser can tail by cursor or reopen after disconnect. A later API/worker replica can recover with task snapshot and subscription. The history shows started chats, grouped by recency, with an approval indicator. Row actions rename (a manual title that generation must keep), archive and restore through an Archived filter, delete after a permanent-removal warning, and request a regenerated title from #54's generator; all are owner-scoped on the backend. Agent icons come from a CRD annotation or generated fallback.

See [Chat and agents](architecture/chat-and-agents.md), [`chats/service.go`](../backend/internal/chats/service.go) and [`a2a/tracker.go`](../backend/internal/a2a/tracker.go).

## Agents, teams and the GitOps flow

The app's New agent/New team forms render reviewable YAML using embedded templates, validate against a planned repository snapshot and open a GitHub App PR. Forms capture model, prompt, members or tools, approval flags and known credential references. The reference destination is `home-ops-agents`: one Flux Kustomization builds the two aggregators and their bundles. The worker polls PR and Agent status; `Ready` must match the generation for rollout. Delete goes through Git and Flux pruning, with identity objects marked to survive pruning. Access to new app-created agents can still require changes in `home-ops`.

A native team compiles AgentTemplates into the lead runtime; a handoff keeps the member's prompt/model/tool behavior and propagates pauses. The coordinator uses one shared MCP service account and forwards the user's token on model calls. See [Chat and agents](architecture/chat-and-agents.md) and [`agents/service.go`](../backend/internal/agents/service.go).

## Identity, credentials and access

- **Login:** Keycloak OIDC; the browser gets an opaque session cookie and the API stores encrypted tokens. CSRF uses Fetch Metadata or a matching Origin. The standard refresh threshold is ten minutes, against an eight-minute followed turn cap.
- **Identity:** API/worker → A2A uses the owner's token. Declarative Kagent agents forward it on model calls; the generic agent uses a Keycloak exchanged token. MCP binds to the published mode: service account, caller passthrough, or upstream key through the fail-closed credential hook.
- **Connected apps:** users can connect/test/replace/remove catalog credentials and see an expired connection. Keys are encrypted with versioned KEK envelopes. Session/webhook encryption uses a separate keyring.
- **Access:** supported gateway CEL is evaluated against realm and client-role claims separately. The gateway still authorizes actual requests.

See [Identity and authorization](architecture/identity-and-auth.md) and [Credentials](architecture/credentials.md).

## Ownership, approvals and sharing

Chat and automation owners control approvals and questions. Kagent pauses the same A2A task using HITL; the approver sees the tool arguments or question. The worker expires approvals (24h default); users can decide inline or from the Inbox, and administrators can cancel without deciding on someone's behalf. The same owner check applies to Web Push actions. A share link exposes a sign-in-gated snapshot with optional tool detail, attachments or pending approvals; revoke disables subsequent reads and file access. Approval decisions, shares and other sensitive app actions have audit records.

See [Approvals and automations](architecture/approvals-and-automations.md), [Sharing](architecture/sharing.md) and [`approvals/service.go`](../backend/internal/approvals/service.go).

## Automations and Inbox

Cron, signed/bearer webhooks and test requests create durable River-backed runs against an agent or team. A trigger key deduplicates recorded firings. The worker uses the owner's current session and connected accounts, creates an owned chat per run and dispatches through the regular streaming tracker. Optional continuity copies a bounded prior response rather than sharing a context. Approval-required, read-only and auto-approve policies govern pauses; notification settings and per-run options govern delivery. Inbox RPCs expose pending approvals and run states.

See [Approvals and automations](architecture/approvals-and-automations.md) and [`automations/run.go`](../backend/internal/automations/run.go).

## Usage, spend limits and observability

The `llm` listener enforces per-user UTC day/calendar-month token budgets using `jwt.sub`, a `sid` guard and the `llm.unmetered` client role. Dragonfly stores ratelimit counters. Harness distinguishes a budget `429` from provider throttling, primarily by error body. OTel traces carry server-owned chat attribution through propagation; model/token facts and daily aggregates in ClickHouse feed the profile Usage page, with a price table applied at query time. Calls without matching ownership spans are attributed by the gateway span's validated `jwt.sub` when a subject mapping exists (other clients, per-client breakdown), and are unattributed otherwise; the live gateway must keep `jwt.sub` and add `jwt.azp` on spans for that path.

See [Usage and budgets](architecture/usage-and-budgets.md), [`backend/clickhouse`](../backend/clickhouse/README.md) and [operator configuration](operations.md#6-agentgateway).

## Attachments, voice and notifications

- **Attachments:** optional S3-backed files; bytes/URL reach A2A as FileParts; card input modes gate attachments on specialized agents. S3 lifecycle is independent of database metadata.
- **Voice:** authenticated audio proxy to Speaches STT/Kokoro TTS with cached model/voice discovery; dictate, read aloud and voice mode use browser Web Audio.
- **Notifications:** worker deliveries via ntfy, per-user Pushover, SMTP and Web Push, with channel tests, event routing and quiet hours. Approval, failure and automation success events are emitted.

See [Chat and agents](architecture/chat-and-agents.md#streaming-recovery-and-files), [Voice](architecture/voice.md) and [Notifications](architecture/notifications.md).

## PWA, mobile and branding

The service worker caches the versioned app shell and uses a navigation allowlist; API data remains live. Updates activate after windows using the old worker close. Android share-target posts pass text/title/URL into a draft; the nginx fallback redirects without the payload. The layout docks the sidebar on wide screens and adapts to mobile drawers, sheets and the visual viewport above the keyboard. Deployment branding supplies the manifest, name, icons and custom CSS; the iOS hint explains Home Screen installation for push.

See [PWA and mobile](architecture/pwa-and-mobile.md) and [branding configuration](operations.md#11-branding).

## Data model

Postgres stores signed-in users and sessions, owned chats/messages/tasks/events/contexts, approvals, automations and runs, attachment metadata, shares and file grants, encrypted credentials and their metadata, GitOps changes, notification settings/devices and audit. Repository migrations use Goose and sqlc queries. Kagent holds its own runtime state; S3 holds objects and ClickHouse holds telemetry and usage. See [Data model and retention](architecture/data-model.md).

## Tech stack and deployment

The app ships OCI images for nginx + SvelteKit/TypeScript (static SPA), the Go API/worker (Connect/protobuf, a2a-go/v2, go-oidc, sqlc, Goose, River), and the Python/ADK generic Kagent runtime. The reference deployment in `home-ops` uses `bjw-s-labs/app-template`, CloudNativePG, Backblaze B2 via S3, and AgentGateway and Kagent/Substrate infrastructure. The browser stays same-origin except for identity-provider redirects. Streaming handlers disable proxy buffering, and optional Kagent callbacks use a separate path from browser RPCs.

See the [operator guide](operations.md), [`server.go`](../backend/internal/server/server.go) and [repository map](architecture/README.md#architecture).

## V1 milestones

The nine checkpoints in [tasks.md](tasks.md#checkpoints) are the implementation record. Deployment notes and spikes capture what was tested at each stage; current behavior is described above.

| Checkpoint                        | Delivered scope                                                                                                                                                         |
| --------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0 · Answers                       | A2A, team/HITL, card, token exchange and credential hook evidence.                                                                                                      |
| 1 · Talk to an agent              | OIDC, agent/team chat, streaming, history and branding.                                                                                                                 |
| 2 · Chat with models              | Generic runtime, model/MCP pickers, first-turn mentions and attachments.                                                                                                |
| 3 · Approvals                     | Inline/Inbox HITL, expiry and ntfy.                                                                                                                                     |
| 4 · Automations                   | Cron, webhooks, durable runs and Inbox results.                                                                                                                         |
| 5 · Your own accounts             | Connected apps, per-user key injection and preflight.                                                                                                                   |
| 6 · Agents and teams from the app | Render, check and submit PRs; rollout status with [known gaps](architecture/known-limitations.md).                                                                      |
| 7 · Usage, limits and access      | Trace-derived usage, LLM budgets and live-policy Access evaluation.                                                                                                     |
| 8 · Voice, sharing and mobile     | Speech, share snapshots, remaining notification channels, PWA, responsive UI and operator guide. [T40](tasks.md#t40--ios-verification) still needs device verification. |

## Open questions

| Original question                  | Resolution                                                                                                                                                                                  |
| ---------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A2A version and reconnect?         | A2A v1.0 via a2a-go/v2. Use `GetTask` and then subscribe; optional push wakes reconciliation. [S1](spikes/s1.md)                                                                            |
| Team approval and per-tool gating? | Native `subAgent` propagates flat HITL pauses on the lead task; separate bindings use `requireApproval: true`. [S2](spikes/s2.md), [S3](spikes/s3.md)                                       |
| Agent cards and icons?             | Read text capability from the card; use `harness.mirceanton.com/icon-url` for a custom icon. [S4](spikes/s4.md)                                                                             |
| Who exchanges user tokens?         | Only the generic runtime uses exchange in this path; native declarative model calls forward the bearer. [S5](spikes/s5.md), [S8](spikes/s8.md)                                              |
| Per-user credential injection?     | Fail-closed gateway external authorization on user-key MCP backends, plus preflight for chat/run UX. [S6](spikes/s6.md), [S7](spikes/s7.md)                                                 |
| iOS standalone sign-in?            | Implementation has a secure redirect/session flow and install hint. Real-device T40 remains open.                                                                                           |
| App name?                          | Deploy-time branding; “Harness” remains the default.                                                                                                                                        |
| Approval expiry?                   | The worker rejects elapsed tool requests, or cancels an unanswered question; Kagent otherwise waits. [S3](spikes/s3.md), [`approvals/service.go`](../backend/internal/approvals/service.go) |

## Decisions and changes from the original design

| Original plan or spike                                                                                                           | Shipped decision and reason                                                                                                                                                                                                                                                                                  |
| -------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Exchange tokens at each agent hop; keep member MCP credentials on a team lead with no identity of its own.                       | Forward the caller's bearer for native model calls; the generic runtime alone exchanges. A shared team SA resolves the one-credential-per-origin conflict on bot MCP. Native handoffs preserve HITL; controller-MCP `invoke_agent` did not, and parallel isolated members are outside Kagent 1.0.2 behavior. |
| Put all agent permissions and objects in a single `homelab-gitops` repo, check every PR in CI and use a merge webhook for state. | Runtime bundles live in `home-ops-agents`, platform/access policy in `home-ops`. Internal preview/open validation plus local lint replaces the removed private-repo Actions workflow. The worker polls PR and rollout state; the missing access wiring and template portability are tracked.                 |
| Use non-streaming push dispatch for long automation work; describe exact execution.                                              | Automations use the normal streaming tracker. Optional A2A push/reconcile code remains available; run records and trigger keys deduplicate recorded firings without promising exactly-once external side effects.                                                                                            |
| Count usage using identity/baggage passed down the stack.                                                                        | Store ownership on a server-created A2A span and join downstream model facts by trace ID. Gateway identity is used independently for budget checks.                                                                                                                                                          |
| Cache app shell including branding assets; accept screenshots as incoming Android shares.                                        | The precache is JS/CSS plus the SPA shell; runtime branding stays deployable. The incoming share contract is text/title/URL, not files.                                                                                                                                                                      |
| Configure voice models and voices statically; deliver all events offered in preferences.                                         | The API discovers the speech inventory by default to avoid stale settings. PR-merged and weekly usage routing options remain without producers.                                                                                                                                                              |

The [original architecture sketch](architecture.png), [architecture decision log](architecture/decisions.md), [spikes](spikes) and [checkpoint notes](deploy) retain the evidence behind the original design and resulting choices.

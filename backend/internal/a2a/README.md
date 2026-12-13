# A2A client, task tracker and agent catalog (T10)

Spike findings this builds on: S1 (A2A v1.0 only, `a2a-go/v2`, gateway URL scheme, reconnect = `GetTask` + `SubscribeToTask`), S2 (team pauses are flat, no `nested`), S3 (HITL extension), S4 (card and CRD fields). Everything below is for the tasks that plug into it.

## Wire rules (all enforced in `gateway.go`)

- Client built from `{GATEWAY_A2A_URL}/agents/{ns}/{name}`, never from the card's own URL. Card = `{endpoint}/.well-known/agent-card.json`.
- Every request carries `Authorization: Bearer <user token>` (a `TokenSource`, called per request), `A2A-Version: 1.0` and `A2A-Extensions: https://kagent.dev/extensions/hitl/v1`. Messages list the extension in `extensions`; HITL responses also carry it in `metadata` (S3).
- A gateway 429 becomes `*StatusError` and a `BUDGET_REACHED` chat error; 401/403 map to `a2a.ErrUnauthenticated` / `ErrUnauthorized`.

## Pieces

| File | What |
| --- | --- |
| `gateway.go` | `Gateway` (URL + http), `AgentClient`: `Stream`, `Send` (non-streaming, `ReturnImmediately` + push URL), `GetTask`, `Subscribe`, `Cancel`, `FetchCard` |
| `hitl.go` | `ToolApprovalResponse`, `AskUserResponse`: typed message builders (S3 shapes) |
| `normalize.go` | `Normalizer`: A2A events to `ChatEvent`s, pure and stateful per task; `Seed` rebuilds state from stored events |
| `errors.go` | `ChatErrorFromError`, `IsAlreadyDecided` (`-32004` on a terminal task) |
| `store.go` | Postgres access, every lookup scoped by owner; `Commit` = events + messages + task state in one transaction |
| `tracker.go` | `Tracker`: `Send`, `StartLong`, `RespondToolApproval`, `RespondAskUser`, `Cancel`, `Resume`, `HandlePush` |
| `module.go` | `Module`, settings, `POST /api/a2a/push/{token}` |
| `../agents/catalog` | `Catalog` + `Service` (`AgentService.ListAgents`) + module |

## Event mapping

| A2A | ChatEvent |
| --- | --- |
| task / status update state | `task_state_change` (A2A v1 state; repeats are dropped) |
| text artifact chunk | `message_started` (first chunk, id = artifact id), `message_delta` (`append`, `last_chunk`) |
| `last_chunk`, or the task finishing / pausing | `message_completed`; also stored in `messages` (author AGENT, `content_parts` = JSON array of protojson `Part`) |
| `function_call` / `function_response` artifact | `tool_call_started` / `tool_call_finished` (`tool_name` is the full Kagent name, `server_id` empty). A response saying "requires confirmation" or `status: pending` keeps the call open |
| `transfer_to_agent` call | no event; later messages carry `agent_name` = the member, and each completed member message also yields `sub_agent_finding` (S2) |
| `invoke_agent` response (controller-MCP teams) | `sub_agent_finding` with the member's text |
| `INPUT_REQUIRED` + HITL payload | `approval_requested`: `Approval{kind, tools[{id, call_id, name, args}], questions, request_id, agent_name, title, description=hint, task_id}`. `chat_id`, `id`, `expires_at`, `origin` are for T18 to fill |
| `INPUT_REQUIRED` without payload | `error` (the send lacked the extension; only cancel works, S3) |
| `FAILED` / `REJECTED` message, tool error text | `error`: `NOT_CONNECTED` (+ `app_id` from the credential service's JSON `server` or `connect=` URL), `BUDGET_REACHED` (429 text), else `OTHER` |

`chat_events.payload` is protojson of `ChatEvent` without `id`; the row id is the event id (T11 sets it when serving). After each commit `pg_notify('harness_chat_events', <thread id>)` fires (`ChatEventsChannel`), also across replicas, so T11 can `LISTEN` instead of polling.

## Behaviour

- **Detached runs.** `Tracker.Send` returns once the first event registered the task (so the caller can already approve or cancel it), then keeps consuming in the tracker's own context, bounded by `MaxRunDuration` (8m, kept below the 10m a user token is guaranteed to stay valid; past it the task is cancelled at the agent and a chat error is stored). One live turn per chat per replica (`ErrBusy`).
- **Ownership.** Threads, contexts and tasks are looked up with the owner id. The context id is server-issued and bound once per thread; a task id that already belongs to another owner or chat is `ErrForeignTask`, and nothing is stored. Callers never pass A2A ids for first turns; for resumes they pass the task id and the tracker checks it belongs to (owner, thread).
- **Reconnect.** A task is "followed" by a lease: whoever consumes it heartbeats `tasks.updated_at` every `Lease/3`. `Resume` (called at api start and every `Lease`) claims open tasks untouched for `Lease` (push-tracked, paused and sign-in-flagged tasks: `ReconcileInterval`) and follows them with `GetTask` then `SubscribeToTask`. Each snapshot is normalised against the thread's stored events (`Seed`), so only what is missing is appended. Run a second replica and they never follow the same task.
- **No token at resume.** Background calls use `UserTokens.TokenForUser(ctx, userID)` first, then the token captured for the turn. When neither works the task stays open with `needs_user_action = true` and one "Sign in again" chat error; it is retried on the next sweep and unflagged when it goes through.
- **Push.** `StartLong` registers `{A2A_PUSH_BASE_URL}/api/a2a/push/{token}` (token = 32 random bytes, only its SHA-256 is stored on the task; Kagent rejects a `token` field, so the secret is in the path). The callback acks `204` and reconciles asynchronously with a fresh `GetTask`; duplicates add nothing. Kagent only accepts `https` public URLs unless `push.allowHttp` / `allowPrivateNetworks` are enabled in its controller config, and callbacks carry no artifacts. Without `A2A_PUSH_BASE_URL`, `StartLong` returns `ErrPushDisabled`.

## What other tasks plug in

- **T05 (auth):** give the module `a2a.WithUserTokens(x)` where `x` implements `TokenForUser(ctx context.Context, userID uuid.UUID) (string, error)` (a fresh access token from the user's stored session, refreshing if needed). Request-scoped callers pass the token as `Turn.Token` (from `auth.AccessToken(ctx)`). For the catalog: `catalog.WithTokenSource(auth.AccessToken)` and `catalog.WithHandlerOptions(connect.WithInterceptors(auth.Interceptor()))`; without a token source `ListAgents` answers `Unauthenticated` outside development.
- **T11 (chats):** build `a2a.NewModule()` / `catalog.NewModule()` once, put the same values in `modules.All()` and pass them to the chats module; use `catalog.Lookup(ctx, name)` for `AgentRef` and kind, `Tracker.Send` per message, `Cancel`, and read `chat_events` (id > cursor) after a `LISTEN harness_chat_events`. The user message row is T11's.
- **T12 (icons):** the catalog always returns `/api/agents/{name}/icon`; the annotation `harness.mirceanton.com/icon-url` is yours to read.
- **T18 (approvals):** `Tracker.AddObserver` (or `a2a.WithObserver`) delivers `TaskInfo{State, Pause}` after each stored update; persist the approval from `Pause` (idempotent, `approvals.task_id` is unique). Decide with `RespondToolApproval(owner, thread, taskID, token, []ToolDecision{{ID: tools[].id, Approved, Reason}})` or `RespondAskUser(..., requestID, answers)`; `ErrAlreadyDecided` means the task finished already (treat expiry races as success). Expiry = `RespondToolApproval` with `Approved:false` and "Approval expired after 24 hours".
- **T19 (worker):** `StartLong` for automation runs (needs push base URL); the module registers the sweeper as a worker so push-tracked tasks are reconciled even without callbacks.

## Settings

`HARNESS_GATEWAY_A2A_URL` (required in production), `HARNESS_A2A_PUSH_BASE_URL`, `HARNESS_A2A_MAX_RUN_DURATION` (8m), `HARNESS_A2A_LEASE` (30s), `HARNESS_A2A_RECONCILE_INTERVAL` (5m), `HARNESS_AGENT_NAMESPACES` (`ai-agents`), `HARNESS_KUBECONFIG` (in-cluster when empty), `HARNESS_A2A_CARD_TTL` (60s). The backend's service account needs `list` on `agents.api.kagent.dev` in the listed namespaces.

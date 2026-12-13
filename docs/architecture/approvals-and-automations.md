# Approvals and automations

## Pause and resume

Harness requests Kagent's HITL extension on A2A sends. A task in `input-required` can carry `tool_approval_request` (tool IDs, arguments and hint), or `ask_user_request` (questions). An A2A observer records the pause and publishes an event for the chat and Inbox; the arguments are the preview. In a native team the member's pause arrives on the lead task, as a flat payload. The reply returns to that task and Kagent resumes the member.

The chat/automation owner submits approval, rejection or answers. An admin can cancel, but cannot decide on someone else's behalf. The service claims the pending record before sending a `tool_approval_response` or `ask_user_response`; it settles and audits the decision, and handles a task that became terminal or a transient resume failure. More than one approval request can occur on one task. The worker sweeps pending requests every minute: after the configured TTL (24h by default), it rejects an expired tool approval, or cancels an unanswered question. A pending pause is distinct from an actively streaming turn and can outlast the eight-minute turn cap.

Sources: [`a2a/hitl.go`](../../backend/internal/a2a/hitl.go), [`approvals/observer.go`](../../backend/internal/approvals/observer.go), [`approvals/service.go`](../../backend/internal/approvals/service.go), [`approvals/expire.go`](../../backend/internal/approvals/expire.go), [S2](../spikes/s2.md) and [S3](../spikes/s3.md).

## Run lifecycle

1. A cron trigger, authenticated webhook or manual test creates a `QUEUED` run and River job in one transaction. `(automation_id, trigger_key)` deduplicates recorded firings. The scheduler checks every 15 seconds, using the automation's time zone and up to ten minutes' catch-up. Webhooks take JSON, with bearer or HMAC authentication; an optional timestamp binds the signature to a five-minute window. An `Idempotency-Key` or supported Alertmanager grouping can deduplicate deliveries; ordinary deliveries without a key are distinct.
2. The worker resolves an agent/team (the generic agent is excluded), obtains a fresh token from the owner's stored session and checks required Connected apps. It renders the prompt and can prepend a bounded excerpt from a previous successful run. Each run creates a fresh owned chat and A2A context. It starts with streaming `Tracker.Send`, including when the API's interactive chat path is idle.
3. Task observers project running, waiting and terminal states onto the run. The Inbox shows owner-scoped pending approvals and run history; the chat and its event stream show details. If the owner no longer has a usable session, a run can fail before dispatch or a paused task can require sign-in to resume.

| Policy            | On tool pause                                                                              | On question            |
| ----------------- | ------------------------------------------------------------------------------------------ | ---------------------- |
| Approval required | Wait for owner; route an approval notification                                             | Wait for owner         |
| Read-only         | A worker job rejects the approval                                                          | Cancel the paused task |
| Auto-approve      | A worker job approves as the owner under the automation policy and records that provenance | Cancel the paused task |

Read-only and auto-approve suppress approval notifications. Read-only is a policy for **approval-gated** tools; it cannot prohibit an ungated write. The automation's “only approvals or failures” option suppresses successful-run notices; user-level event routing and quiet hours still apply. Policies and run state are independent of GitOps review for agent definitions.

The **API** handles definitions, webhooks, test requests, owner decisions and Inbox RPCs. The **worker** handles cron, queued runs, automatic pause decisions, expiry and notification delivery. Both can follow A2A and use shared Postgres state; webhooks that trigger automations are distinct from A2A push callbacks.

Sources: [`automations/scheduler.go`](../../backend/internal/automations/scheduler.go), [`webhook.go`](../../backend/internal/automations/webhook.go), [`run.go`](../../backend/internal/automations/run.go), [`observer.go`](../../backend/internal/automations/observer.go), [`module.go`](../../backend/internal/automations/module.go) and [checkpoint 4](../deploy/checkpoint-4.md).

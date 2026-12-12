# automations (T22)

Cron and webhook triggers that start agent runs as the automation's owner. Deployment and operations: [docs/deploy/checkpoint-4.md](../../../docs/deploy/checkpoint-4.md).

## How a run happens

1. A **trigger** (cron fire time, webhook delivery, test) calls `Service.trigger`: in one transaction it inserts a `runs` row (`QUEUED`, `trigger_key`) and a River job `automations.run`. `UNIQUE(automation_id, trigger_key)` makes a repeated trigger a no-op, so retries and replicas can't start two runs. Test runs get a unique `test:` key.
2. `RunWorker` (any replica) resolves the target (refusing the generic agent and anything not an agent or team), takes the owner's token (`TokenForUser`), renders the prompt, optionally prepends the continuity summary, creates the chat (thread origin `AUTOMATION_RUN`, owner = automation owner, user message = the prompt) and links it to the run, then `Tracker.Send`s it. A fresh chat means a fresh A2A `contextId`.
3. `Service.TaskUpdated` (an `a2a.Observer`) maps the task's states onto the run (`RUNNING`, `WAITING`, `SUCCEEDED`, `FAILED`, `CANCELED`; an ended run never changes) and sends the "finished" notification. Failed agent tasks are already notified by the tracker; runs that never start are notified by `Service.fail`.
4. **Read-only** runs: when the task pauses, `automations.read_only` rejects the approvals (`approvals.Service.Reject`, or `Cancel` for `ask_user`). It's a job because the tracker is still consuming the paused turn when the observer fires. **Approval-required** runs need nothing: T18 routes approvals to the owner.

## Cron

`ScheduleWorker` runs every 15 s (River periodic job, leader-enqueued) and starts a run for every fire time in `(max(now-10m, automation.updated_at), now]`, keyed by the fire time in UTC. Schedules are evaluated in the automation's time zone.

## Webhook contract

`POST /api/automations/{id}/webhook`, JSON body ≤ 256 KiB. Authenticate with either

- `Authorization: Bearer <secret>`, or
- `X-Harness-Signature: sha256=<lowercase hex HMAC-SHA256(secret, raw body)>`; with `X-Harness-Timestamp: <unix seconds>` the HMAC covers `"<timestamp>." + raw body` and the timestamp must be within 5 minutes of the server clock.

`Sign(secret, timestamp, body)` produces the header value. Any authentication failure is the same `401 {"error":"unauthorized"}`. Idempotency: `Idempotency-Key` header, else a hash of an Alertmanager-shaped body (`groupKey`), else every delivery runs.

The secret (`whsec_…`, 32 random bytes) is stored encrypted with the session keyring, returned once by `CreateAutomation` (`webhook_secret`) and by `RotateWebhookSecret`.

## Wiring

- `modules.All()` builds this module before approvals: `approvals.WithRuns(automations.Runs)` makes the approvals module's `InboxService` handler delegate `ListRuns`/`CancelRun` (a service can be registered once), and `ApprovalNotifier` silences approval notifications for read-only runs.
- Needs the a2a tracker, the agent catalog (built in worker mode too), the user token provider, `notify.Service`, the approval service and the session keyring.

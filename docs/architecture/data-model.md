# Data model and retention

## Postgres

The backend runs Goose migrations and uses sqlc queries. The reference deployment backs the database with CloudNativePG. The API and worker share app state and River job tables; Kagent owns its own task/agent memory. The following groups cover the app tables at [migration 00012](../../backend/migrations/00012_push_devices.sql).

| Tables                                  | Contents and consumers                                                                                                                                                       |
| --------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `users`, `sessions`                     | Internal UUID mapped to Keycloak `sub`, profile, admin flag and preferences; hashed opaque session IDs, sealed OIDC tokens and expiry.                                       |
| `threads`, `messages`, `agent_contexts` | Owned chat, target, title and origin; rendered parts and message idempotency key; binding to the runtime's A2A context.                                                      |
| `tasks`, `chat_events`                  | Upstream task identity, state, reconciliation/lease fields and callback hash; ordered normalized events for snapshot/replay/live tail.                                       |
| `approvals`                             | Owner, task, HITL kind and request key, tool/question payload, pending/claimed/decision state, timestamps and reason.                                                        |
| `automations`, `runs`                   | Owned trigger, target, policy, prompt, encrypted webhook secret, schedule and notifications; run trigger key, linked chat, state and error.                                  |
| `attachments`                           | Upload metadata and object key, scoped to owner and thread; object bytes are in S3.                                                                                          |
| `shares`, `share_attachments`           | Immutable chat projection/options, revocation timestamp and optional grants for original attachments.                                                                        |
| `connected_apps`, `credentials`         | Account/state/scope metadata, plus encrypted credentials with wrapped data key and KEK ID.                                                                                   |
| `agent_requests`, `agent_changes`       | The initial schema's request table; the current GitOps proposal lifecycle uses `agent_changes` (operation, PR, requester, state and conditions).                             |
| `notification_settings`, `push_devices` | Channel settings/destinations (including optional personal Pushover token), event matrix and quiet hours; device endpoints and subscription keys tied to a VAPID public key. |
| `audit_log`                             | Actor/action/subject and metadata for actions such as approval decisions, shares, Connected apps and agent-change proposals.                                                 |

`users.preferences` is JSON for theme, accent, density, interface font, UI scale, default model, dictation language, voice and read-aloud choice. `notification_settings` is separate JSON for per-channel details, event routing and time-zoned quiet hours. Notification settings do not use the Connected apps credential envelope; protect Postgres and backups. See [`settings/settings.go`](../../backend/internal/settings/settings.go), [`notify/routing.go`](../../backend/internal/notify/routing.go), [`backend/migrations`](../../backend/migrations), [`backend/queries`](../../backend/queries).

Schema evolution: `00001` establishes core tables; `00002` adds A2A tracking fields, `00003` idempotency, `00004` usernames, `00005` HITL request tracking, `00006` admin state, `00007` run errors, `00008` auto-approve, `00009` credential envelopes, `00010` GitOps changes, `00011` share grants and `00012` push devices.

## External storage and lifecycle

| Store               | Lifecycle                                                                                                                                                                                                                                                                                                                   |
| ------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Postgres            | Conversation history, run and audit records have no scheduled retention in the app. The worker cleans expired sessions every 15 minutes (default idle 7 days and absolute 30 days). Expired approvals retain a decision record; credential rewrap is not pruning. Shares can be revoked without deleting the snapshot row.  |
| S3-compatible store | Optional attachment bytes (Backblaze B2 in the reference deployment). Bucket lifecycle controls deletion; metadata can outlive the object. Presigned URLs have a separate, short expiry.                                                                                                                                    |
| ClickHouse          | Collector owns `telemetry.otel_traces` (reference exporter TTL seven days). Embedded DDL creates `harness_usage.trace_owners` and `model_calls` (400-day TTL), `capture_owners` / `capture_calls` MVs, joined `facts`, and a `daily` refreshable materialized view; for other clients, `call_subjects` / `user_subjects` / `trace_sources` with their capture MVs, joined `caller_facts` and `daily_callers`. Dropping usage history loses reporting, not chat state. |

For backup and restore, including session/credential keys and VAPID, see [operator guide §14](../operations.md#14-backups-and-retention). SQL and attribution details are in [Usage and budgets](usage-and-budgets.md) and [`backend/clickhouse`](../../backend/clickhouse/README.md).

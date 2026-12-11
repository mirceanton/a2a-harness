# Database migrations

Application schema is managed by goose. River's schema is deliberately not copied
into goose SQL: T19 will register River with `rivermigrate` at startup, using the
same pgx pool. River owns the exact schema version for the installed River module,
so duplicating its DDL would couple this app migration to River internals. The
migration integration test exercises goose up/down/up; when T19 adds River, its
test must exercise `rivermigrate` up/down/up as well (and startup must be
idempotent). River tables are not required by the T03 application migration.

The initial migration adds `chat_events` for durable ordered StreamChat replay
and `sessions` for T05 server-side sessions. `sessions.id_hash` is a hash of the
cookie identifier; token bytes are opaque encrypted data and must be encrypted
before persistence. `webhook_secret_hash` stores only a hash so automation
webhook secrets are not recoverable from the database.

CHECK-constrained state and kind strings use unprefixed `SCREAMING_SNAKE_CASE`
in Postgres (for example `WORKING`, `PENDING`). API code maps these values to
protobuf enum names, which carry their protobuf prefixes.

The API currently exposes `TaskState` for runs, while the database persists the
richer run lifecycle `QUEUED`, `RUNNING`, `WAITING`, `SUCCEEDED`, `FAILED`,
`CANCELED`. T22 should map queued to `TASK_STATE_SUBMITTED`, running to
`TASK_STATE_WORKING`, waiting to `TASK_STATE_INPUT_REQUIRED`, succeeded to
`TASK_STATE_COMPLETED`, failed to `TASK_STATE_FAILED`, and canceled to
`TASK_STATE_CANCELED`.

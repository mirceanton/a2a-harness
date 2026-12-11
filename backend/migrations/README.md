# Database migrations

Application schema is managed by goose. River's schema is managed by
`rivermigrate` at startup in BOTH api and worker modes (api inserts jobs, so it
needs the tables too). River uses its own advisory-lock migration guard
internally, so no app-level lock is needed. The worker module (registered last
in `modules.All()`) runs `rivermigrate.Migrate(ctx, DirectionUp, nil)` which is
idempotent — consecutive calls are no-ops. River tables are not listed in goose
SQL because River owns the exact schema version for the installed River module.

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

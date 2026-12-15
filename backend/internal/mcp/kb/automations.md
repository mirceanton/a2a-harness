# Automations

An automation runs an agent or team on a trigger, as its owner. Runs are metered against the owner like
chats. Only the owner sees and manages their automations.

## Triggers

Exactly one per automation, fixed at creation:

- **Schedule** — a 5-field cron expression in an IANA time zone (default UTC). `@every` is not supported.
  Example: `0 7 * * 1-5` fires weekdays at 07:00.
- **Webhook** — a server-issued signed URL. The signing secret is shown **only** on create and on rotate;
  hand it to the user. Callers POST JSON to the URL; the body is the payload. A paused automation's webhook
  answers 409.

## Target

An existing specialized agent or team from `list_agents`. The generic chat agent and bare models are not
valid targets. The target is resolved against the catalog at create/update.

## Prompt template

A Go `text/template` rendered with the trigger payload. For a webhook the payload is the JSON body; for a
schedule it is the cron fire data. Field access `{{ .field }}`, `{{ json . }}`, and the helpers `upper`,
`lower`, `trim`, `join`, `truncate`, `default` plus the builtins (`index`, `len`, `printf`, `and`, `or`,
`not`, `eq`, `range`). A non-object payload is exposed as `.payload`. The rendered prompt must stay under the
chat message limit.

## Policy

What happens when a run raises a tool approval:

- `read_only` (default) — tool calls that would pause are refused; the run stays read-only.
- `approval_required` — the run pauses and waits for the owner to approve in the Inbox.
- `auto_approve` — tool approvals are approved automatically; `ask_user` pauses cancel the run.

`notify_only_approval_or_failure` limits notifications to runs that need approval or fail. `continuity`
includes the previous run's summary in a fresh context.

## Managing

`create_automation`, `update_automation` (full replacement, trigger type fixed), `pause_automation`,
`delete_automation`, `rotate_webhook_secret`. `test_automation` starts one run now with an optional sample
payload. `list_automation_runs` shows runs newest first: state, trigger description, title, error and
timestamps. Use it to check a test run's outcome.
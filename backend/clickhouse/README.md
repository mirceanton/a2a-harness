# Usage storage

The API applies the embedded numbered SQL statements in order when ClickHouse
is configured and automatic migrations are enabled. The worker does not need
a ClickHouse login. The deployer provisions the user and grants on
`harness_usage.*` and SELECT on `telemetry.otel_traces`; the collector must have
created `otel_traces` before the first migration. Keep the statements idempotent
and add a new file to evolve the schema.

The collector retains the original spans for seven days. The two insert-time
views persist only the fields needed for usage for 400 days. A gateway span
can arrive before its attribution span; a normal view joins them by trace ID
at read time, and the UTC daily rollup refreshes every five minutes. Repeated
exports of the same model span are deduplicated by trace and span ID before
aggregation. Usage starts with instrumentation; older traces cannot be
safely assigned to chat owners.

Only successful gateway model server spans count. Tokens come from the
gateway, avoiding double counting ADK spans or upstream gateway client spans.
Each trace is rooted in an API/worker A2A call for an owned chat. Delegated
calls on that trace count for the initiating user and the chat's team;
direct model chats have no agent breakdown. `agent_runs` counts distinct
model-bearing A2A dispatches, including a resume if it makes another model
call. A loss of trace propagation leaves calls unattributed; a member JWT
cannot reassign them to another user.

Set `HARNESS_CLICKHOUSE_URL` (HTTP(S), no credentials in the URL),
`HARNESS_CLICKHOUSE_USER`, and `HARNESS_CLICKHOUSE_PASSWORD` (or its `_FILE`
variant) on the API. The YAML model price table, loaded from the backend's
`HARNESS_CONFIG`, is keyed by the requested gateway model alias:

```yaml
usage_model_prices:
  self-hosted-model:
    input_per_million: 0
    output_per_million: 0
```

Rates are USD per million tokens, applied at query time to the reporting
window. Usage totals include unpriced requests, but their cost contribution
is zero. Set the rates for every billed alias before using spend as an
estimate. Updating a rate changes historical estimates; these figures are
not a provider invoice.

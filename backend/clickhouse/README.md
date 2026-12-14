# Usage storage

The API applies the embedded numbered SQL statements in order, on the first
usage request, when ClickHouse is configured and automatic migrations are
enabled; a failure (ClickHouse down, `otel_traces` not created yet by the
collector) makes that request "unavailable" and is retried on the next one, it
never stops the API from starting. The worker does not need a ClickHouse login.
The deployer provisions the user with exactly:

```sql
GRANT SELECT, INSERT, CREATE DATABASE, CREATE TABLE, CREATE VIEW, DROP TABLE ON harness_usage.* TO harness_usage;
GRANT SELECT ON telemetry.otel_traces TO harness_usage;
```

The views are created with the default `SQL SECURITY DEFINER`, so the
collector's own user needs nothing beyond its INSERT on `otel_traces`: the
capture views write as the harness user. Keep the statements idempotent and add
a new file to evolve the schema.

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

## Other clients (issue #107)

Gateway model calls made by other clients (OpenCode, the CLI client, ...) are
attributed by the caller's identity instead of a Harness trace:

- `capture_subjects` copies `jwt.sub` and `jwt.azp` out of the same successful
  gateway model spans into `call_subjects` (spans without a subject are
  skipped). `jwt.sub` is a default gateway span attribute; `jwt.azp` is a
  custom CEL attribute the gateway owner must add. **The live tracing policy
  currently removes `jwt.sub` and emits no `azp`**
  (`examples/agentgateway/observability/tracing-usage.yaml` is the reference
  change); until it lands, other-client traffic stays unattributed and the
  report degrades to harness-only totals.
- `user_subjects` maps a Keycloak subject to the Harness owner UUID. The API
  writes it from the authenticated session on a usage request — never from
  client-supplied identity — so the mapping is as trustworthy as the login.
  Subjects without a mapping (service accounts, users who never signed in to
  the harness) stay unattributed, matching the budgets' `sid` guard.
- `caller_facts` joins `model_calls` to `call_subjects` by trace and span ID
  and to `user_subjects` by subject, **excluding any trace that has an
  ownership row**. Trace ownership wins, so a harness call whose span also
  carries the user's subject is counted once, and a late ownership span moves
  the call from other-client to harness at read time without duplicating it.
  `daily_callers` rolls these calls up by UTC day, owner, client and model
  every five minutes.
- The dispatch kind (chat vs automation) comes from the `harness.source`
  attribute on the ownership span, captured into `trace_sources`. Dispatches
  recorded before the marker existed have no row and count as chats.

Attribution trusts the gateway's validated JWT claims, not anything the
caller controls: `sub` is asserted by Keycloak and the spans are emitted by
the gateway itself. As with all capture views, whoever can export spans to
the collector can inflate usage; that boundary is the collector's ingestion
policy, unchanged here. Budget status plays no role: `llm.unmetered` drops
the limiter descriptors only, so exempt users see the same numbers.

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

## Checking attribution

Usage counts gateway model calls whose trace was started by the Harness
backend (the `harness.a2a` span) or, failing that, whose span carries a
mapped `jwt.sub` (other clients). If the agent runtime drops the
`traceparent` it receives and the span carries no subject, the call is
recorded by the gateway but cannot be assigned to anyone. This lists model
spans that neither path claims, per day, which should stay near zero once
the gateway keeps `jwt.sub` on spans:

```sql
SELECT toDate(called_at) AS day, count() AS unattributed
FROM harness_usage.model_calls FINAL
WHERE trace_id NOT IN (SELECT trace_id FROM harness_usage.trace_owners)
  AND (trace_id, span_id) NOT IN (SELECT trace_id, span_id FROM harness_usage.call_subjects)
  AND called_at < now() - INTERVAL 10 MINUTE
GROUP BY day ORDER BY day DESC
```

Calls that have a subject but no owner mapping (service accounts, users who
never opened the Usage page) are captured in `call_subjects` yet excluded
from `caller_facts`; they are expected, not a propagation loss.

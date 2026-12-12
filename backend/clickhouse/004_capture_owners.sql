CREATE MATERIALIZED VIEW IF NOT EXISTS harness_usage.capture_owners
TO harness_usage.trace_owners AS
SELECT
    TraceId AS trace_id,
    Timestamp AS started_at,
    toUUIDOrZero(SpanAttributes['harness.owner_id']) AS owner,
    toUUIDOrZero(SpanAttributes['harness.chat_id']) AS chat,
    SpanAttributes['harness.agent'] AS target,
    SpanAttributes['harness.model'] != '' AS model_chat
FROM telemetry.otel_traces
WHERE ServiceName IN ('harness-api', 'harness-worker')
  AND SpanName = 'harness.a2a'
  AND SpanKind = 'Client'
  AND TraceId != ''
  AND owner != toUUID('00000000-0000-0000-0000-000000000000')
  AND chat != toUUID('00000000-0000-0000-0000-000000000000')

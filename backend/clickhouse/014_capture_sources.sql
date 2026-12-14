CREATE MATERIALIZED VIEW IF NOT EXISTS harness_usage.capture_sources
TO harness_usage.trace_sources AS
SELECT
    TraceId AS trace_id,
    Timestamp AS started_at,
    SpanAttributes['harness.source'] AS source
FROM telemetry.otel_traces
WHERE ServiceName IN ('harness-api', 'harness-worker')
  AND SpanName = 'harness.a2a'
  AND SpanKind = 'Client'
  AND TraceId != ''
  AND SpanAttributes['harness.source'] != ''

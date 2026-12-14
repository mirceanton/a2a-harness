CREATE MATERIALIZED VIEW IF NOT EXISTS harness_usage.capture_subjects
TO harness_usage.call_subjects AS
SELECT
    TraceId AS trace_id,
    SpanId AS span_id,
    Timestamp AS called_at,
    SpanAttributes['jwt.sub'] AS subject,
    SpanAttributes['jwt.azp'] AS client
FROM telemetry.otel_traces
WHERE ServiceName = 'agentgateway' AND SpanKind = 'Server'
  AND TraceId != '' AND SpanId != ''
  AND SpanAttributes['gen_ai.request.model'] != ''
  AND toUInt16OrZero(SpanAttributes['http.response.status_code']) BETWEEN 200 AND 299
  AND SpanAttributes['jwt.sub'] != ''

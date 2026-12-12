CREATE MATERIALIZED VIEW IF NOT EXISTS harness_usage.capture_calls
TO harness_usage.model_calls AS
SELECT
    TraceId AS trace_id,
    SpanId AS span_id,
    Timestamp AS called_at,
    coalesce(
        nullIf(SpanAttributes['agw.ai.original_model'], ''),
        SpanAttributes['gen_ai.request.model']
    ) AS model,
    SpanAttributes['harness.actor'] AS actor,
    toUInt64OrZero(SpanAttributes['gen_ai.usage.input_tokens']) AS input_tokens,
    toUInt64OrZero(SpanAttributes['gen_ai.usage.output_tokens']) AS output_tokens
FROM telemetry.otel_traces
WHERE ServiceName = 'agentgateway' AND SpanKind = 'Server'
  AND TraceId != '' AND SpanId != ''
  AND SpanAttributes['gen_ai.request.model'] != ''
  AND toUInt16OrZero(SpanAttributes['http.response.status_code']) BETWEEN 200 AND 299

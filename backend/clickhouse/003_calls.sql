CREATE TABLE IF NOT EXISTS harness_usage.model_calls
(
    trace_id String,
    span_id String,
    called_at DateTime64(9, 'UTC'),
    model LowCardinality(String),
    actor LowCardinality(String),
    input_tokens UInt64,
    output_tokens UInt64
)
ENGINE = ReplacingMergeTree
ORDER BY (trace_id, span_id)
TTL toDateTime(called_at) + INTERVAL 400 DAY

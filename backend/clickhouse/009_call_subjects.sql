CREATE TABLE IF NOT EXISTS harness_usage.call_subjects
(
    trace_id String,
    span_id String,
    called_at DateTime64(9, 'UTC'),
    subject String,
    client LowCardinality(String)
)
ENGINE = ReplacingMergeTree
ORDER BY (trace_id, span_id)
TTL toDateTime(called_at) + INTERVAL 400 DAY

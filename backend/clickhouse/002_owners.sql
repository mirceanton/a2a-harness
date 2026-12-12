CREATE TABLE IF NOT EXISTS harness_usage.trace_owners
(
    trace_id String,
    started_at DateTime64(9, 'UTC'),
    owner UUID,
    chat UUID,
    target LowCardinality(String),
    model_chat Bool
)
ENGINE = ReplacingMergeTree
ORDER BY trace_id
TTL toDateTime(started_at) + INTERVAL 400 DAY

CREATE TABLE IF NOT EXISTS harness_usage.trace_sources
(
    trace_id String,
    started_at DateTime64(9, 'UTC'),
    source LowCardinality(String)
)
ENGINE = ReplacingMergeTree
ORDER BY trace_id
TTL toDateTime(started_at) + INTERVAL 400 DAY

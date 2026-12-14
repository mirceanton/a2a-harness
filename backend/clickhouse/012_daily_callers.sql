CREATE MATERIALIZED VIEW IF NOT EXISTS harness_usage.daily_callers
REFRESH EVERY 5 MINUTE
ENGINE = MergeTree
ORDER BY (owner, day, client, model)
AS SELECT
    toDate(called_at, 'UTC') AS day,
    owner,
    client,
    model,
    sum(input_tokens) AS input_tokens,
    sum(output_tokens) AS output_tokens,
    count() AS requests
FROM harness_usage.caller_facts
GROUP BY day, owner, client, model

CREATE MATERIALIZED VIEW IF NOT EXISTS harness_usage.daily
REFRESH EVERY 5 MINUTE
ENGINE = MergeTree
ORDER BY (owner, day, model, agent)
AS SELECT
    toDate(called_at, 'UTC') AS day,
    owner,
    model,
    agent,
    sum(input_tokens) AS input_tokens,
    sum(output_tokens) AS output_tokens,
    count() AS requests,
    uniqExactState(chat) AS chats,
    uniqExactIfState(trace_id, agent != '') AS agent_runs
FROM harness_usage.facts
GROUP BY day, owner, model, agent

CREATE VIEW IF NOT EXISTS harness_usage.facts AS
SELECT
    c.trace_id AS trace_id,
    c.called_at AS called_at,
    o.owner AS owner,
    o.chat AS chat,
    c.model AS model,
    if(o.model_chat, '', o.target) AS agent,
    c.input_tokens AS input_tokens,
    c.output_tokens AS output_tokens
FROM (SELECT * FROM harness_usage.model_calls FINAL) AS c
INNER JOIN (SELECT * FROM harness_usage.trace_owners FINAL) AS o USING (trace_id)

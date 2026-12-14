CREATE VIEW IF NOT EXISTS harness_usage.caller_facts AS
SELECT
    c.trace_id AS trace_id,
    c.called_at AS called_at,
    s.owner AS owner,
    c.model AS model,
    cs.client AS client,
    c.input_tokens AS input_tokens,
    c.output_tokens AS output_tokens
FROM (SELECT * FROM harness_usage.model_calls FINAL) AS c
INNER JOIN (SELECT * FROM harness_usage.call_subjects FINAL) AS cs USING (trace_id, span_id)
INNER JOIN (SELECT * FROM harness_usage.user_subjects FINAL) AS s ON cs.subject = s.subject
WHERE c.trace_id NOT IN (SELECT trace_id FROM harness_usage.trace_owners FINAL)
  AND s.owner != toUUID('00000000-0000-0000-0000-000000000000')

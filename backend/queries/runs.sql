-- name: CreateRun :one
INSERT INTO runs (automation_id,trigger_key,owner_id,state,trigger_description) VALUES ($1,$2,$3,$4,$5) RETURNING *;

-- name: CreateRunIfAbsent :one
INSERT INTO runs (automation_id,trigger_key,owner_id,state,trigger_description)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (automation_id,trigger_key) DO NOTHING
RETURNING *;

-- name: ListAutomationRuns :many
SELECT * FROM runs WHERE automation_id=$1 ORDER BY started_at DESC,id LIMIT $2 OFFSET $3;

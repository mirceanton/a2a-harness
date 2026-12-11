-- name: CreateRun :one
INSERT INTO runs (automation_id,owner_id,state,trigger_description) VALUES ($1,$2,$3,$4) RETURNING *;

-- name: ListAutomationRuns :many
SELECT * FROM runs WHERE automation_id=$1 ORDER BY started_at DESC,id LIMIT $2 OFFSET $3;

-- name: CreateTask :one
INSERT INTO tasks (owner_id,thread_id,a2a_task_id,a2a_context_id,state) VALUES ($1,$2,$3,$4,$5) RETURNING *;

-- name: GetOwnedTask :one
SELECT * FROM tasks WHERE owner_id=$1 AND thread_id=$2 AND a2a_task_id=$3;

-- name: UpdateTaskState :one
UPDATE tasks SET state=$2,updated_at=now() WHERE id=$1 RETURNING *;

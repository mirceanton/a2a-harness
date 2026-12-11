-- name: CreateTask :one
INSERT INTO tasks (owner_id,thread_id,a2a_task_id,a2a_context_id,state) VALUES ($1,$2,$3,$4,$5) RETURNING *;

-- name: GetOwnedTask :one
SELECT * FROM tasks WHERE owner_id=$1 AND thread_id=$2 AND a2a_task_id=$3;

-- name: UpdateTaskState :one
UPDATE tasks SET state=$2,updated_at=now() WHERE id=$1 RETURNING *;

-- name: TrackTask :one
-- Inserts a task or refreshes one this owner already has. A task id issued to another owner never matches,
-- so no row is returned and the caller must reject it.
INSERT INTO tasks (owner_id,thread_id,a2a_task_id,a2a_context_id,state,agent_namespace,agent_name,push_token_hash,deadline)
VALUES ($1,$2,$3,$4,$5,$6,$7,sqlc.narg(push_token_hash),sqlc.narg(deadline))
ON CONFLICT (a2a_task_id) DO UPDATE SET state=EXCLUDED.state,
    push_token_hash=COALESCE(EXCLUDED.push_token_hash,tasks.push_token_hash),
    deadline=COALESCE(EXCLUDED.deadline,tasks.deadline),
    updated_at=now()
WHERE tasks.owner_id=EXCLUDED.owner_id AND tasks.thread_id=EXCLUDED.thread_id AND tasks.a2a_context_id=EXCLUDED.a2a_context_id
RETURNING *;

-- name: GetTaskByID :one
SELECT * FROM tasks WHERE id=$1;

-- name: GetTaskByPushTokenHash :one
SELECT * FROM tasks WHERE push_token_hash=$1;

-- name: SetTaskTracking :one
UPDATE tasks SET state=$2,needs_user_action=$3,updated_at=now() WHERE id=$1 RETURNING *;

-- name: ListOpenTasks :many
SELECT * FROM tasks WHERE state IN ('SUBMITTED','WORKING','INPUT_REQUIRED','AUTH_REQUIRED') ORDER BY created_at,id;

-- name: ListOwnedThreadTasks :many
SELECT * FROM tasks WHERE owner_id=$1 AND thread_id=$2 ORDER BY created_at,id;

-- name: HeartbeatTask :exec
UPDATE tasks SET updated_at=now() WHERE id=$1;

-- name: ClaimStaleTask :one
-- Atomically takes over a task nobody has touched for stale_seconds: a lease, so replicas never follow the same task.
UPDATE tasks SET updated_at=now()
WHERE id=sqlc.arg(id) AND updated_at < now() - make_interval(secs => sqlc.arg(stale_seconds)::float8)
RETURNING *;

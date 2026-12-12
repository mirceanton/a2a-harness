-- name: CreateMessage :one
INSERT INTO messages (thread_id,author,agent_name,content_parts,a2a_task_id) VALUES ($1,$2,$3,$4,$5) RETURNING *;

-- name: ListThreadMessages :many
SELECT * FROM messages WHERE thread_id=$1 ORDER BY created_at,id;

-- name: CreateUserMessage :one
-- Returns no row when the (thread, request id) pair already exists: the send is a repeat.
INSERT INTO messages (thread_id,author,content_parts,request_id) VALUES ($1,'USER',$2,sqlc.narg(request_id))
ON CONFLICT (thread_id,request_id) WHERE request_id IS NOT NULL DO NOTHING RETURNING *;

-- name: GetMessageByRequestID :one
SELECT * FROM messages WHERE thread_id=$1 AND request_id=$2;

-- name: DeleteMessage :exec
DELETE FROM messages WHERE id=$1;

-- name: LastAgentMessage :one
SELECT * FROM messages WHERE thread_id=$1 AND author='AGENT' ORDER BY created_at DESC,id DESC LIMIT 1;

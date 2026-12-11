-- name: CreateMessage :one
INSERT INTO messages (thread_id,author,agent_name,content_parts,a2a_task_id) VALUES ($1,$2,$3,$4,$5) RETURNING *;

-- name: ListThreadMessages :many
SELECT * FROM messages WHERE thread_id=$1 ORDER BY created_at,id;

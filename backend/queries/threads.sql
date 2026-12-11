-- name: CreateThread :one
INSERT INTO threads (owner_id,target_kind,agent_name,target,model_id,mcp_server_ids,title,origin) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING *;

-- name: GetOwnedThread :one
SELECT * FROM threads WHERE id=$1 AND owner_id=$2;

-- name: ListOwnedThreads :many
SELECT * FROM threads WHERE owner_id=$1 ORDER BY last_activity DESC,id LIMIT $2 OFFSET $3;

-- name: DeleteOwnedThread :execrows
DELETE FROM threads WHERE id=$1 AND owner_id=$2;

-- name: TouchThread :exec
UPDATE threads SET last_activity=now() WHERE id=$1;

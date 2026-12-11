-- name: AppendChatEvent :one
INSERT INTO chat_events (thread_id,payload) VALUES ($1,$2) RETURNING *;

-- name: ReplayChatEvents :many
SELECT * FROM chat_events WHERE thread_id=$1 AND id>$2 ORDER BY id;

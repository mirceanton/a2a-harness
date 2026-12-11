-- name: AppendChatEvent :one
INSERT INTO chat_events (thread_id,payload) VALUES ($1,$2) RETURNING *;

-- name: ReplayChatEvents :many
SELECT * FROM chat_events WHERE thread_id=$1 AND id>$2 ORDER BY id;

-- name: NotifyChatEvent :exec
-- Wakes listeners (other replicas included) on channel harness_chat_events; the payload is the thread id.
SELECT pg_notify('harness_chat_events', sqlc.arg(thread_id)::text);

-- name: ListChatEventsAfter :many
SELECT * FROM chat_events WHERE thread_id=$1 AND id>$2 ORDER BY id LIMIT $3;

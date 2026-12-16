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

-- name: GetThread :one
SELECT * FROM threads WHERE id=$1;

-- name: SetThreadTarget :one
UPDATE threads SET target_kind=$3,agent_name=$4,target=$5,model_id=$6,mcp_server_ids=$7
WHERE id=$1 AND owner_id=$2 RETURNING *;

-- name: LockThreadTarget :exec
-- Called once the first message was accepted: the target stops changing and the title is the first message
-- (a title the user already set is kept). Sending also restores an archived chat to the active history.
UPDATE threads SET target_locked=true,title=CASE WHEN title='' THEN $2 ELSE title END,last_activity=now(),archived_at=NULL WHERE id=$1;

-- name: RenameOwnedThread :one
-- A manual rename marks the title so automatic generation (issue #54) leaves it alone, and bumps
-- title_revision so a generation already in flight cannot overwrite the newer manual title.
UPDATE threads SET title=$3,title_manual=true,title_revision=title_revision+1 WHERE id=$1 AND owner_id=$2 RETURNING *;

-- name: SetThreadArchived :one
-- Archiving keeps the first archive time; unarchiving clears it.
UPDATE threads SET archived_at=CASE WHEN sqlc.arg(archived)::bool THEN COALESCE(archived_at,now()) ELSE NULL END
WHERE id=$1 AND owner_id=$2 RETURNING *;

-- name: GetOwnedChat :one
SELECT t.*,
  EXISTS(SELECT 1 FROM approvals a JOIN tasks k ON k.id=a.task_id WHERE k.thread_id=t.id AND a.state='PENDING') AS waiting_for_approval,
  COALESCE((SELECT r.automation_id::text FROM runs r WHERE r.thread_id=t.id),'')::text AS automation_id
FROM threads t WHERE t.id=$1 AND t.owner_id=$2;

-- name: ListOwnedChats :many
-- Started chats only (target locked), newest first, keyset-paginated by (last_activity, id).
-- archived=false (the default) lists active chats; archived=true lists only archived ones.
SELECT t.*,
  EXISTS(SELECT 1 FROM approvals a JOIN tasks k ON k.id=a.task_id WHERE k.thread_id=t.id AND a.state='PENDING') AS waiting_for_approval,
  COALESCE((SELECT r.automation_id::text FROM runs r WHERE r.thread_id=t.id),'')::text AS automation_id
FROM threads t
WHERE t.owner_id=sqlc.arg(owner_id) AND t.target_locked
  AND (t.archived_at IS NOT NULL)=sqlc.arg(archived)::bool
  AND (NOT sqlc.arg(model_only)::bool OR t.target_kind='MODEL')
  AND (sqlc.narg(agent_name)::text IS NULL OR t.agent_name=sqlc.narg(agent_name)::text)
  AND (sqlc.narg(after_activity)::timestamptz IS NULL OR (t.last_activity,t.id) < (sqlc.narg(after_activity)::timestamptz,sqlc.narg(after_id)::uuid))
ORDER BY t.last_activity DESC,t.id DESC
LIMIT sqlc.arg(page_size);

-- name: HasOpenTask :one
SELECT EXISTS(SELECT 1 FROM tasks WHERE thread_id=$1 AND state IN ('SUBMITTED','WORKING','INPUT_REQUIRED','AUTH_REQUIRED'));

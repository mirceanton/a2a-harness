-- name: CreateRun :one
INSERT INTO runs (automation_id,trigger_key,owner_id,state,trigger_description) VALUES ($1,$2,$3,$4,$5) RETURNING *;

-- name: CreateRunIfAbsent :one
INSERT INTO runs (automation_id,trigger_key,owner_id,state,trigger_description)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (automation_id,trigger_key) DO NOTHING
RETURNING *;

-- name: ListAutomationRuns :many
SELECT * FROM runs WHERE automation_id=$1 ORDER BY started_at DESC,id LIMIT $2 OFFSET $3;

-- name: GetRun :one
SELECT * FROM runs WHERE id=$1;

-- name: GetRunByThread :one
SELECT * FROM runs WHERE thread_id=$1;

-- name: AttachRunThread :one
-- The worker claims a queued run by giving it its chat; a run that was canceled or already started matches nothing.
UPDATE runs SET thread_id=$2,state='RUNNING' WHERE id=$1 AND state='QUEUED' AND thread_id IS NULL RETURNING *;

-- name: SetRunStateByThread :one
-- Follows the chat's task. A run that already ended (including one the owner canceled) never changes again.
UPDATE runs SET state=sqlc.arg(state)::text,error=sqlc.arg(error)::text,
  finished_at=CASE WHEN sqlc.arg(state)::text IN ('SUCCEEDED','FAILED','CANCELED') THEN now() ELSE NULL END
WHERE thread_id=$1 AND state<>sqlc.arg(state)::text AND state NOT IN ('SUCCEEDED','FAILED','CANCELED') RETURNING *;

-- name: FinishRun :one
UPDATE runs SET state=sqlc.arg(state)::text,error=sqlc.arg(error)::text,finished_at=now() WHERE id=$1 AND state NOT IN ('SUCCEEDED','FAILED','CANCELED') RETURNING *;

-- name: ListLastRuns :many
SELECT DISTINCT ON (r.automation_id) r.id,r.automation_id,r.thread_id,r.state,r.trigger_description,r.error,r.started_at,r.finished_at,
  COALESCE(t.title,'')::text AS title
FROM runs r LEFT JOIN threads t ON t.id=r.thread_id
WHERE r.automation_id=ANY(sqlc.arg(ids)::uuid[])
ORDER BY r.automation_id,r.started_at DESC,r.id;

-- name: ListRunViews :many
-- Runs with their chat title and the automation's target. owner_id narrows to one owner and automation_id to one automation (both optional).
SELECT r.id,r.automation_id,r.thread_id,r.state,r.trigger_description,r.error,r.started_at,r.finished_at,
  COALESCE(t.title,'')::text AS title,a.name AS automation_name,a.target
FROM runs r JOIN automations a ON a.id=r.automation_id LEFT JOIN threads t ON t.id=r.thread_id
WHERE (sqlc.narg(owner_id)::uuid IS NULL OR r.owner_id=sqlc.narg(owner_id)::uuid)
  AND (sqlc.narg(automation_id)::uuid IS NULL OR r.automation_id=sqlc.narg(automation_id)::uuid)
  AND (sqlc.narg(id)::uuid IS NULL OR r.id=sqlc.narg(id)::uuid)
  AND (sqlc.narg(thread_id)::uuid IS NULL OR r.thread_id=sqlc.narg(thread_id)::uuid)
  AND (sqlc.narg(started_after)::timestamptz IS NULL OR r.started_at>=sqlc.narg(started_after)::timestamptz)
  AND (cardinality(sqlc.arg(states)::text[])=0 OR r.state=ANY(sqlc.arg(states)::text[]))
ORDER BY r.started_at DESC,r.id
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: ListApprovalWaits :many
-- Approval wait intervals for the given chats; a still-pending approval waits until now.
SELECT k.thread_id,a.created_at,COALESCE(a.decided_at,now()) AS decided_at
FROM approvals a JOIN tasks k ON k.id=a.task_id
WHERE k.thread_id=ANY(sqlc.arg(thread_ids)::uuid[])
ORDER BY k.thread_id,a.created_at;

-- name: PreviousRunThread :one
-- The newest finished, non-test run before this one that has a chat: the source of the continuity summary.
SELECT r.thread_id FROM runs r
WHERE r.automation_id=$1 AND r.id<>$2 AND r.thread_id IS NOT NULL AND r.trigger_key NOT LIKE 'test:%'
  AND r.state IN ('SUCCEEDED','FAILED','CANCELED') AND r.started_at<=(SELECT s.started_at FROM runs s WHERE s.id=$2)
ORDER BY r.started_at DESC,r.id DESC LIMIT 1;

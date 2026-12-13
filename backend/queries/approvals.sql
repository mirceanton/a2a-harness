-- name: CreateApproval :one
-- One row per pause: a repeated snapshot of a pause already stored (decided or not) inserts nothing.
INSERT INTO approvals (task_id,owner_id,requesting_agent,member_agent,title,description,kind,fingerprint,request_id,tools,questions,expires_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
ON CONFLICT (task_id,fingerprint) DO NOTHING
RETURNING *;

-- name: GetApproval :one
SELECT a.*, k.thread_id, k.a2a_task_id, k.a2a_context_id FROM approvals a JOIN tasks k ON k.id=a.task_id WHERE a.id=$1;

-- name: ListApprovalsForOwner :many
-- Pending first (soonest expiry first), then decided newest first. chat_id and include_decided narrow or widen it.
SELECT a.*, k.thread_id, k.a2a_task_id, k.a2a_context_id, u.display_name AS owner_display_name, u.username AS owner_username FROM approvals a JOIN tasks k ON k.id=a.task_id JOIN users u ON u.id=a.owner_id
WHERE (sqlc.arg(all_users)::bool OR a.owner_id=sqlc.arg(owner_id))
  AND (sqlc.narg(chat_id)::uuid IS NULL OR k.thread_id=sqlc.narg(chat_id)::uuid)
  AND ((NOT sqlc.arg(all_users)::bool AND sqlc.arg(include_decided)::bool) OR a.state='PENDING')
ORDER BY (a.state='PENDING') DESC,
  CASE WHEN a.state='PENDING' THEN a.expires_at END ASC,
  a.created_at DESC, a.id
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountPendingApprovals :one
SELECT count(*) FROM approvals WHERE owner_id=$1 AND state='PENDING';

-- name: ListThreadApprovals :many
SELECT sqlc.embed(a), k.a2a_task_id FROM approvals a JOIN tasks k ON k.id=a.task_id
WHERE k.thread_id=$1 AND a.owner_id=$2 AND (sqlc.arg(include_pending)::bool OR a.state<>'PENDING')
ORDER BY a.created_at,a.id;

-- name: CountAllPendingApprovals :one
SELECT count(*) FROM approvals WHERE state='PENDING';

-- name: TransitionApproval :one
-- The single guard against two deciders (owner, admin cancel, expiry job, task update): only a row still in from_state moves.
UPDATE approvals SET state=sqlc.arg(to_state),decided_at=now(),decision_reason=sqlc.arg(reason)
WHERE id=sqlc.arg(id) AND state=sqlc.arg(from_state) RETURNING *;

-- name: RevertApproval :execrows
-- Puts an approval back to PENDING when sending the decision to the agent failed, so it can be retried.
UPDATE approvals SET state='PENDING',decided_at=NULL,decision_reason=''
WHERE id=sqlc.arg(id) AND state=sqlc.arg(from_state);

-- name: ListDueApprovals :many
SELECT a.id FROM approvals a WHERE a.state='PENDING' AND a.expires_at<=sqlc.arg(now)::timestamptz ORDER BY a.expires_at LIMIT sqlc.arg(row_limit)::int;

-- name: ResolvePendingApprovalsForTask :many
-- The task moved on without an answer from the app (cancelled in the chat, finished, resumed elsewhere).
UPDATE approvals SET state=sqlc.arg(to_state),decided_at=now(),decision_reason=sqlc.arg(reason)
FROM tasks k WHERE k.id=approvals.task_id AND k.a2a_task_id=sqlc.arg(a2a_task_id) AND k.owner_id=approvals.owner_id AND approvals.state='PENDING'
RETURNING approvals.*;

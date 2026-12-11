-- name: CreateApproval :one
INSERT INTO approvals (task_id,owner_id,requesting_agent,title,description,diff,expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING *;

-- name: ListPendingApprovals :many
SELECT * FROM approvals WHERE owner_id=$1 AND state='APPROVAL_STATE_PENDING' ORDER BY expires_at,id LIMIT $2 OFFSET $3;

-- name: DecideApproval :one
UPDATE approvals SET state=$3,decided_at=now() WHERE id=$1 AND owner_id=$2 AND state='APPROVAL_STATE_PENDING' RETURNING *;

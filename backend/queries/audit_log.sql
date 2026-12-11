-- name: CreateAuditLogEntry :one
INSERT INTO audit_log (actor_id,action,subject_type,subject_id,details) VALUES ($1,$2,$3,$4,$5) RETURNING *;

-- name: ListAuditLogForSubject :many
SELECT * FROM audit_log WHERE subject_type=$1 AND subject_id=$2 ORDER BY occurred_at DESC,id DESC LIMIT $3;

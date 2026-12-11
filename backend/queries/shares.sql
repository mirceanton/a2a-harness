-- name: CreateShare :one
INSERT INTO shares (owner_id,thread_id,snapshot,options) VALUES ($1,$2,$3,$4) RETURNING *;

-- name: GetActiveShare :one
SELECT * FROM shares WHERE id=$1 AND revoked_at IS NULL;

-- name: RevokeOwnedShare :execrows
UPDATE shares SET revoked_at=now() WHERE id=$1 AND owner_id=$2 AND revoked_at IS NULL;

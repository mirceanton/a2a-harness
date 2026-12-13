-- name: CreateShare :one
INSERT INTO shares (id,owner_id,thread_id,snapshot,options) VALUES ($1,$2,$3,$4,$5)
RETURNING id,thread_id,options,created_at,revoked_at;

-- name: GetActiveShare :one
SELECT snapshot FROM shares WHERE id=$1 AND revoked_at IS NULL;

-- name: ListOwnedShares :many
SELECT id,thread_id,options,created_at,revoked_at FROM shares s
WHERE s.thread_id=sqlc.arg(thread_id) AND s.owner_id=sqlc.arg(owner_id)
  AND (sqlc.narg(after_id)::uuid IS NULL OR (s.created_at,s.id) < (
    SELECT p.created_at,p.id FROM shares p
    WHERE p.id=sqlc.narg(after_id)::uuid AND p.thread_id=s.thread_id AND p.owner_id=s.owner_id
  ))
ORDER BY s.created_at DESC,s.id DESC LIMIT sqlc.arg(page_size);

-- name: RevokeOwnedShare :execrows
UPDATE shares SET revoked_at=now(), snapshot='{}' WHERE id=$1 AND owner_id=$2 AND revoked_at IS NULL;

-- name: GetOwnedShareRevocation :one
SELECT revoked_at FROM shares WHERE id=$1 AND owner_id=$2;

-- name: AddShareAttachment :exec
INSERT INTO share_attachments (share_id,attachment_id) VALUES ($1,$2);

-- name: RemoveShareAttachments :exec
DELETE FROM share_attachments WHERE share_id=$1;

-- name: GetSharedAttachment :one
SELECT a.* FROM share_attachments sa
JOIN shares s ON s.id=sa.share_id
JOIN attachments a ON a.id=sa.attachment_id AND a.thread_id=s.thread_id AND a.owner_id=s.owner_id
WHERE s.id=sqlc.arg(share_id) AND a.id=sqlc.arg(attachment_id) AND s.revoked_at IS NULL;

-- name: CreateAttachment :one
INSERT INTO attachments (owner_id,thread_id,s3_key,name,content_type,size_bytes) VALUES ($1,$2,$3,$4,$5,$6) RETURNING *;

-- name: ListThreadAttachments :many
SELECT * FROM attachments WHERE thread_id=$1 ORDER BY created_at,id;

-- name: GetAttachment :one
SELECT * FROM attachments WHERE id=$1 AND owner_id=$2;

-- name: GetAttachmentsByIDs :many
SELECT * FROM attachments WHERE thread_id=$1 AND id = ANY($2::uuid[]) ORDER BY created_at,id;

-- name: MarkAttachmentExpired :exec
UPDATE attachments SET expired=true WHERE id=$1;

-- name: GetAttachmentByID :one
SELECT * FROM attachments WHERE id=$1;

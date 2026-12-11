-- name: CreateAttachment :one
INSERT INTO attachments (owner_id,thread_id,s3_key,name,content_type,size_bytes) VALUES ($1,$2,$3,$4,$5,$6) RETURNING *;

-- name: ListThreadAttachments :many
SELECT * FROM attachments WHERE thread_id=$1 ORDER BY created_at,id;

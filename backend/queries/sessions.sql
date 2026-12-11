-- name: CreateSession :one
INSERT INTO sessions (id_hash,user_id,encrypted_tokens,expires_at) VALUES ($1,$2,$3,$4) RETURNING *;

-- name: GetSession :one
SELECT * FROM sessions WHERE id_hash=$1 AND expires_at>now();

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id_hash=$1;

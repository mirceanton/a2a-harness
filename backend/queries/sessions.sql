-- name: CreateSession :one
INSERT INTO sessions (id_hash,user_id,encrypted_tokens,expires_at) VALUES ($1,$2,$3,$4) RETURNING *;

-- name: GetSession :one
SELECT * FROM sessions WHERE id_hash=$1 AND expires_at>now();

-- name: GetLatestSessionForUser :one
SELECT * FROM sessions WHERE user_id=$1 AND expires_at>now()
ORDER BY updated_at DESC LIMIT 1;

-- name: TouchSession :exec
UPDATE sessions SET expires_at=$2, updated_at=now()
WHERE id_hash=$1 AND updated_at < $3;

-- name: UpdateSessionTokens :exec
UPDATE sessions SET encrypted_tokens=$2, updated_at=now()
WHERE id_hash=$1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id_hash=$1;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE expires_at <= now();

-- name: UpsertCredential :exec
INSERT INTO credentials (owner_id,app_id,kek_id,wrapped_dek,ciphertext) VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (owner_id,app_id) DO UPDATE SET kek_id=EXCLUDED.kek_id,wrapped_dek=EXCLUDED.wrapped_dek,
    ciphertext=EXCLUDED.ciphertext,updated_at=now();

-- name: GetCredential :one
-- The hot path of credential injection: one primary-key lookup, status included.
SELECT c.kek_id,c.wrapped_dek,c.ciphertext,a.status FROM credentials c
JOIN connected_apps a ON a.owner_id=c.owner_id AND a.app_id=c.app_id
WHERE c.owner_id=$1 AND c.app_id=$2;

-- name: LockCredential :one
SELECT kek_id,wrapped_dek,ciphertext FROM credentials WHERE owner_id=$1 AND app_id=$2 FOR UPDATE;

-- name: ListCredentialsToRewrap :many
SELECT owner_id,app_id,kek_id,wrapped_dek FROM credentials WHERE kek_id<>$1 ORDER BY owner_id,app_id LIMIT $2;

-- name: RewrapCredential :execrows
-- Compare-and-swap on the old wrapped key: a concurrent replace changed it, so the row is left alone.
UPDATE credentials SET kek_id=$3,wrapped_dek=$4 WHERE owner_id=$1 AND app_id=$2 AND wrapped_dek=$5;

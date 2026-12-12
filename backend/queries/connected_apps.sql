-- name: UpsertConnectedApp :one
INSERT INTO connected_apps (owner_id,app_id,credential_type,status,scopes,mcp_server_ids) VALUES ($1,$2,$3,$4,$5,$6)
ON CONFLICT (owner_id,app_id) DO UPDATE SET credential_type=EXCLUDED.credential_type,status=EXCLUDED.status,scopes=EXCLUDED.scopes,mcp_server_ids=EXCLUDED.mcp_server_ids RETURNING *;

-- name: ListConnectedApps :many
SELECT * FROM connected_apps WHERE owner_id=$1 ORDER BY added_at,id;

-- name: DeleteConnectedApp :execrows
DELETE FROM connected_apps WHERE owner_id=$1 AND app_id=$2;

-- name: GetConnectedApp :one
SELECT * FROM connected_apps WHERE owner_id=$1 AND app_id=$2;

-- name: PutConnectedApp :one
-- Connect or replace: the status returns to CONNECTED; added_at keeps the first connection time.
INSERT INTO connected_apps (owner_id,app_id,credential_type,status,scopes,mcp_server_ids,account_name)
VALUES ($1,$2,$3,'CONNECTED',$4,$5,$6)
ON CONFLICT (owner_id,app_id) DO UPDATE SET credential_type=EXCLUDED.credential_type,status='CONNECTED',
    scopes=EXCLUDED.scopes,mcp_server_ids=EXCLUDED.mcp_server_ids,account_name=EXCLUDED.account_name,rejected_at=NULL
RETURNING *;

-- name: SetConnectedAppAccount :one
-- A successful Test: the app is CONNECTED again and the provider-reported identity is refreshed.
UPDATE connected_apps SET status='CONNECTED',rejected_at=NULL,account_name=$3,scopes=$4
WHERE owner_id=$1 AND app_id=$2 RETURNING *;

-- name: MarkConnectedAppExpired :execrows
UPDATE connected_apps SET status='EXPIRED',rejected_at=now() WHERE owner_id=$1 AND app_id=$2 AND status<>'EXPIRED';

-- name: TouchConnectedApp :exec
UPDATE connected_apps SET last_used_at=now() WHERE owner_id=$1 AND app_id=$2;

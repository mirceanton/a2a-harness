-- name: UpsertConnectedApp :one
INSERT INTO connected_apps (owner_id,app_id,credential_type,status,scopes,mcp_server_ids) VALUES ($1,$2,$3,$4,$5,$6)
ON CONFLICT (owner_id,app_id) DO UPDATE SET credential_type=EXCLUDED.credential_type,status=EXCLUDED.status,scopes=EXCLUDED.scopes,mcp_server_ids=EXCLUDED.mcp_server_ids RETURNING *;

-- name: ListConnectedApps :many
SELECT * FROM connected_apps WHERE owner_id=$1 ORDER BY added_at,id;

-- name: DeleteConnectedApp :execrows
DELETE FROM connected_apps WHERE owner_id=$1 AND app_id=$2;

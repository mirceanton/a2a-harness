-- name: CreateAutomation :one
INSERT INTO automations (owner_id,name,trigger_kind,cron_expression,time_zone,webhook_secret_encrypted,target,prompt_template,policy,notification_settings,continuity) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING *;

-- name: GetOwnedAutomation :one
SELECT * FROM automations WHERE id=$1 AND owner_id=$2;

-- name: ListOwnedAutomations :many
SELECT * FROM automations WHERE owner_id=$1 ORDER BY created_at DESC,id LIMIT $2 OFFSET $3;

-- name: DeleteOwnedAutomation :execrows
DELETE FROM automations WHERE id=$1 AND owner_id=$2;

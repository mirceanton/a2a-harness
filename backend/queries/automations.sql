-- name: CreateAutomation :one
INSERT INTO automations (owner_id,name,trigger_kind,cron_expression,time_zone,webhook_secret_encrypted,target,prompt_template,policy,notification_settings,continuity) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING *;

-- name: GetOwnedAutomation :one
SELECT * FROM automations WHERE id=$1 AND owner_id=$2;

-- name: ListOwnedAutomations :many
SELECT * FROM automations WHERE owner_id=$1 ORDER BY created_at DESC,id LIMIT $2 OFFSET $3;

-- name: DeleteOwnedAutomation :execrows
DELETE FROM automations WHERE id=$1 AND owner_id=$2;

-- name: GetAutomation :one
SELECT * FROM automations WHERE id=$1;

-- name: UpdateOwnedAutomation :one
UPDATE automations SET name=$3,cron_expression=$4,time_zone=$5,target=$6,prompt_template=$7,policy=$8,
  notification_settings=$9,continuity=$10,paused=$11,updated_at=now()
WHERE id=$1 AND owner_id=$2 RETURNING *;

-- name: SetOwnedAutomationPaused :one
UPDATE automations SET paused=$3,updated_at=now() WHERE id=$1 AND owner_id=$2 RETURNING *;

-- name: SetOwnedWebhookSecret :execrows
UPDATE automations SET webhook_secret_encrypted=$3,updated_at=now() WHERE id=$1 AND owner_id=$2 AND trigger_kind='WEBHOOK';

-- name: ReencryptWebhookSecret :execrows
UPDATE automations SET webhook_secret_encrypted=$3 WHERE id=$1 AND webhook_secret_encrypted=$2 AND trigger_kind='WEBHOOK';

-- name: ListScheduledAutomations :many
SELECT * FROM automations WHERE trigger_kind='CRON' AND NOT paused ORDER BY created_at,id;

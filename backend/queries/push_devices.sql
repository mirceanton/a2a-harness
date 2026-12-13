-- name: RegisterPushDevice :execrows
INSERT INTO push_devices (user_id, endpoint, p256dh, auth, vapid_public_key)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (endpoint) DO UPDATE
SET p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth, vapid_public_key = EXCLUDED.vapid_public_key,
    id = CASE WHEN (push_devices.p256dh, push_devices.auth, push_devices.vapid_public_key)
                   IS DISTINCT FROM (EXCLUDED.p256dh, EXCLUDED.auth, EXCLUDED.vapid_public_key)
              THEN gen_random_uuid() ELSE push_devices.id END
WHERE push_devices.user_id = EXCLUDED.user_id;

-- name: PushDeviceRegistered :one
SELECT EXISTS(SELECT 1 FROM push_devices WHERE user_id = $1 AND endpoint = $2 AND vapid_public_key = $3);

-- name: ListPushDevices :many
SELECT * FROM push_devices WHERE user_id = $1 AND vapid_public_key = $2 ORDER BY id;

-- name: RemovePushDevice :exec
DELETE FROM push_devices WHERE user_id = $1 AND endpoint = $2;

-- name: PrunePushDevice :exec
DELETE FROM push_devices WHERE id = $1;

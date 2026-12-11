-- name: GetNotificationSettings :one
SELECT * FROM notification_settings WHERE user_id=$1;

-- name: UpsertNotificationSettings :one
INSERT INTO notification_settings (user_id,channels,event_matrix,quiet_hours) VALUES ($1,$2,$3,$4)
ON CONFLICT (user_id) DO UPDATE SET channels=EXCLUDED.channels,event_matrix=EXCLUDED.event_matrix,quiet_hours=EXCLUDED.quiet_hours,updated_at=now() RETURNING *;

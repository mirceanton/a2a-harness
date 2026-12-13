-- +goose Up
CREATE TABLE push_devices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint text NOT NULL UNIQUE,
    p256dh text NOT NULL,
    auth text NOT NULL,
    vapid_public_key text NOT NULL
);
CREATE INDEX push_devices_user_idx ON push_devices (user_id);

-- +goose Down
DROP TABLE push_devices;

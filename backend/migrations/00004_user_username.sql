-- +goose Up
ALTER TABLE users ADD COLUMN username text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE users DROP COLUMN username;

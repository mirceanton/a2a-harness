-- +goose Up
-- Mirrors the admin role from the last login so background jobs (which have no session) can apply it.
ALTER TABLE users ADD COLUMN is_admin boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE users DROP COLUMN is_admin;

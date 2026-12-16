-- +goose Up
-- Archived chats stay readable but leave the default list and accept no messages.
ALTER TABLE threads ADD COLUMN archived boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE threads DROP COLUMN archived;
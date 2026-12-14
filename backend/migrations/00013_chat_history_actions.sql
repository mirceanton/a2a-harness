-- +goose Up
-- History actions (issue #57): archive hides a chat from the active list without deleting it;
-- title_manual marks a title the user chose by renaming, so automatic title generation (issue #54)
-- must not overwrite it. title_revision counts title changes so #54's asynchronous generator can
-- guard its write against a concurrent rename; the generator clears title_manual atomically with
-- the generated title write (an accepted RegenerateChatTitle is an explicit override).
ALTER TABLE threads ADD COLUMN archived_at timestamptz;
ALTER TABLE threads ADD COLUMN title_manual boolean NOT NULL DEFAULT false;
ALTER TABLE threads ADD COLUMN title_revision bigint NOT NULL DEFAULT 0;
-- Archived chats are listed separately; the active list keeps using threads_owner_activity_idx.
CREATE INDEX threads_owner_archived_activity_idx ON threads(owner_id,last_activity DESC,id) WHERE archived_at IS NOT NULL;
-- +goose Down
DROP INDEX threads_owner_archived_activity_idx;
ALTER TABLE threads DROP COLUMN title_revision;
ALTER TABLE threads DROP COLUMN title_manual;
ALTER TABLE threads DROP COLUMN archived_at;
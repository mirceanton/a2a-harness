-- +goose Up
-- T10 task tracking: where a task runs, the secret that authenticates its push callbacks,
-- and a flag for tasks whose owner must act (for example sign in again) before it can resume.
ALTER TABLE tasks
    ADD COLUMN agent_namespace text NOT NULL DEFAULT '',
    ADD COLUMN agent_name text NOT NULL DEFAULT '',
    ADD COLUMN push_token text,
    ADD COLUMN needs_user_action boolean NOT NULL DEFAULT false,
    ADD COLUMN deadline timestamptz;
CREATE UNIQUE INDEX tasks_push_token_idx ON tasks(push_token) WHERE push_token IS NOT NULL;
CREATE INDEX tasks_open_idx ON tasks(updated_at) WHERE state IN ('SUBMITTED','WORKING','INPUT_REQUIRED','AUTH_REQUIRED');

-- +goose Down
DROP INDEX tasks_open_idx;
DROP INDEX tasks_push_token_idx;
ALTER TABLE tasks
    DROP COLUMN deadline,
    DROP COLUMN needs_user_action,
    DROP COLUMN push_token,
    DROP COLUMN agent_name,
    DROP COLUMN agent_namespace;

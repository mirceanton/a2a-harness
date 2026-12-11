-- +goose Up
-- T11: a client-supplied request id makes SendMessage idempotent per chat.
ALTER TABLE messages ADD COLUMN request_id text;
CREATE UNIQUE INDEX messages_thread_request_idx ON messages(thread_id,request_id) WHERE request_id IS NOT NULL;

-- +goose Down
DROP INDEX messages_thread_request_idx;
ALTER TABLE messages DROP COLUMN request_id;

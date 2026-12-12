-- +goose Up
-- Why a run failed, shown in the Inbox; empty while the run is fine.
ALTER TABLE runs ADD COLUMN error text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE runs DROP COLUMN error;

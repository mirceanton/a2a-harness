-- +goose Up
-- A task can pause more than once, so an approval is one pause (identified by a fingerprint of the request), not one task.
ALTER TABLE approvals DROP CONSTRAINT approvals_task_id_key;
ALTER TABLE approvals
    ADD COLUMN kind text NOT NULL DEFAULT 'TOOL_APPROVAL' CHECK (kind IN ('TOOL_APPROVAL','ASK_USER')),
    ADD COLUMN fingerprint text NOT NULL DEFAULT '',
    ADD COLUMN request_id text NOT NULL DEFAULT '',
    ADD COLUMN tools jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN questions jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN member_agent text NOT NULL DEFAULT '',
    ADD COLUMN decision_reason text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX approvals_task_fingerprint_idx ON approvals(task_id,fingerprint);
CREATE INDEX approvals_due_idx ON approvals(expires_at) WHERE state='PENDING';

-- +goose Down
DROP INDEX approvals_due_idx;
DROP INDEX approvals_task_fingerprint_idx;
ALTER TABLE approvals
    DROP COLUMN decision_reason,
    DROP COLUMN member_agent,
    DROP COLUMN questions,
    DROP COLUMN tools,
    DROP COLUMN request_id,
    DROP COLUMN fingerprint,
    DROP COLUMN kind;
DELETE FROM approvals a USING approvals b WHERE a.task_id=b.task_id AND a.id<b.id;
ALTER TABLE approvals ADD CONSTRAINT approvals_task_id_key UNIQUE (task_id);

-- +goose Up
-- Adds the AUTO_APPROVE policy. Dropping and re-adding the CHECK is metadata-only for existing rows
-- (every stored value stays valid) and the constraint keeps its name.
ALTER TABLE automations DROP CONSTRAINT automations_policy_check;
ALTER TABLE automations ADD CONSTRAINT automations_policy_check CHECK (policy IN ('READ_ONLY','APPROVAL_REQUIRED','AUTO_APPROVE'));

-- +goose Down
-- Automations on the removed policy fall back to the safe default before the narrower check returns.
UPDATE automations SET policy = 'READ_ONLY' WHERE policy = 'AUTO_APPROVE';
ALTER TABLE automations DROP CONSTRAINT automations_policy_check;
ALTER TABLE automations ADD CONSTRAINT automations_policy_check CHECK (policy IN ('READ_ONLY','APPROVAL_REQUIRED'));

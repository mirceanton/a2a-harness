-- +goose Up
-- T28: agent and team changes opened as GitHub PRs from the app. One row per PR; the row is the app's own record of
-- who asked, what was proposed (spec, protojson AgentChangeSpec) and how far the rollout has come. Only one change
-- per agent or team name may be active (PR_OPEN or MERGED) at a time.
CREATE TABLE agent_changes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('AGENT', 'TEAM')),
    name text NOT NULL,
    operation text NOT NULL CHECK (operation IN ('CREATE', 'EDIT', 'DELETE')),
    requested_by uuid REFERENCES users(id) ON DELETE SET NULL,
    requester_name text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'PR_OPEN' CHECK (state IN ('PR_OPEN', 'MERGED', 'READY', 'FAILED', 'CLOSED')),
    branch text NOT NULL DEFAULT '',
    pr_number bigint NOT NULL DEFAULT 0,
    pr_url text NOT NULL DEFAULT '',
    -- metadata.generation of the live Agent when the PR was opened (edits are ready once it moves on).
    base_generation bigint NOT NULL DEFAULT 0,
    message text NOT NULL DEFAULT '',
    conditions jsonb NOT NULL DEFAULT '[]',
    spec jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    merged_at timestamptz
);
CREATE UNIQUE INDEX agent_changes_active_name_idx ON agent_changes(name) WHERE state IN ('PR_OPEN', 'MERGED');
CREATE INDEX agent_changes_name_idx ON agent_changes(name, created_at DESC);
CREATE INDEX agent_changes_active_idx ON agent_changes(state) WHERE state IN ('PR_OPEN', 'MERGED', 'FAILED');

-- +goose Down
DROP TABLE agent_changes;

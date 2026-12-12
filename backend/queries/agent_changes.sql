-- name: CreateAgentChange :one
INSERT INTO agent_changes (id, kind, name, operation, requested_by, requester_name, branch, base_generation, spec)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING *;

-- name: GetAgentChange :one
SELECT * FROM agent_changes WHERE id = $1;

-- name: SetAgentChangePR :one
UPDATE agent_changes SET pr_number = $2, pr_url = $3, updated_at = now() WHERE id = $1 RETURNING *;

-- name: FailAgentChangeOpen :exec
-- The PR could not be opened: the row stays as a record but no longer blocks the name.
UPDATE agent_changes SET state = 'CLOSED', message = $2, updated_at = now() WHERE id = $1 AND state = 'PR_OPEN';

-- name: ListTrackedAgentChanges :many
-- Changes whose rollout is still being followed: PR waiting, merged, or failed within a day of the merge.
SELECT * FROM agent_changes
WHERE state IN ('PR_OPEN', 'MERGED') OR (state = 'FAILED' AND merged_at > now() - interval '24 hours')
ORDER BY created_at;

-- name: ListAgentChangesForListing :many
-- The newest change per name that the Agents page shows next to the live agent.
SELECT DISTINCT ON (name) * FROM agent_changes
WHERE state IN ('PR_OPEN', 'MERGED', 'FAILED')
ORDER BY name, created_at DESC;

-- name: SetAgentChangeState :one
UPDATE agent_changes SET state = $2, message = $3, conditions = $4,
    merged_at = COALESCE(merged_at, $5), updated_at = now()
WHERE id = $1 RETURNING *;

-- name: TouchAgentChange :exec
UPDATE agent_changes SET message = $2, conditions = $3, updated_at = now() WHERE id = $1;

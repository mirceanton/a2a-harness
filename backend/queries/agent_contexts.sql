-- name: CreateAgentContext :one
INSERT INTO agent_contexts (owner_id,thread_id,agent_name,a2a_context_id) VALUES ($1,$2,$3,$4) RETURNING *;

-- name: GetOwnedAgentContext :one
SELECT * FROM agent_contexts WHERE owner_id=$1 AND thread_id=$2;

-- name: CreateAgentContextIfAbsent :one
INSERT INTO agent_contexts (owner_id,thread_id,agent_name,a2a_context_id) VALUES ($1,$2,$3,$4)
ON CONFLICT (thread_id) DO UPDATE SET thread_id=agent_contexts.thread_id
WHERE agent_contexts.owner_id=EXCLUDED.owner_id
RETURNING *;

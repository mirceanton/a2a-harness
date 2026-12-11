-- name: CreateAgentContext :one
INSERT INTO agent_contexts (owner_id,thread_id,agent_name,a2a_context_id) VALUES ($1,$2,$3,$4) RETURNING *;

-- name: GetOwnedAgentContext :one
SELECT * FROM agent_contexts WHERE owner_id=$1 AND thread_id=$2;

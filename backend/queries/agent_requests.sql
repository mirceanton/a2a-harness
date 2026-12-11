-- name: CreateAgentRequest :one
INSERT INTO agent_requests (requested_by,kind,name,state) VALUES ($1,$2,$3,$4) RETURNING *;

-- name: GetAgentRequest :one
SELECT * FROM agent_requests WHERE id=$1;

-- name: UpdateAgentRequestState :one
UPDATE agent_requests SET state=$2,updated_at=now() WHERE id=$1 RETURNING *;

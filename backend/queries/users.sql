-- name: CreateUser :one
INSERT INTO users (keycloak_subject, username, display_name, email) VALUES ($1,$2,$3,$4)
ON CONFLICT (keycloak_subject) DO UPDATE SET username=EXCLUDED.username,display_name=EXCLUDED.display_name,email=EXCLUDED.email,updated_at=now()
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id=$1;

-- name: DeleteUser :exec
DELETE FROM users WHERE id=$1;

-- name: SetUserAdmin :exec
UPDATE users SET is_admin=$2 WHERE id=$1;

-- name: GetUserIDBySubject :one
-- Credential injection maps the gateway's Keycloak subject to the user row on every MCP request.
SELECT id FROM users WHERE keycloak_subject=$1;

-- name: SetUserPreferences :exec
UPDATE users SET preferences=$2, updated_at=now() WHERE id=$1;

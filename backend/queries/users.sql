-- name: CreateUser :one
INSERT INTO users (keycloak_subject, display_name, email) VALUES ($1,$2,$3)
ON CONFLICT (keycloak_subject) DO UPDATE SET display_name=EXCLUDED.display_name,email=EXCLUDED.email,updated_at=now()
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id=$1;

-- name: DeleteUser :exec
DELETE FROM users WHERE id=$1;

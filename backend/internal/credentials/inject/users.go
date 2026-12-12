package inject

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// DBUsers maps subjects through the users table.
type DBUsers struct{ Queries *db.Queries }

// UserID returns the harness user of a Keycloak subject, or ErrNoUser.
func (u DBUsers) UserID(ctx context.Context, subject string) (uuid.UUID, error) {
	id, err := u.Queries.GetUserIDBySubject(ctx, subject)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNoUser
	}
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.UUID(id.Bytes), nil
}

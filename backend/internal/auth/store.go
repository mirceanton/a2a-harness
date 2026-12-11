package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

type TokenSet struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	IDToken      string    `json:"id_token"`
	Expiry       time.Time `json:"expiry"`
}

type Session struct {
	IDHash    []byte
	UserID    string
	Tokens    TokenSet
	ExpiresAt time.Time
	CreatedAt time.Time
}

type Store struct {
	queries *db.Queries
	keyring *Keyring
}

func NewStore(q *db.Queries, keyring *Keyring) *Store { return &Store{queries: q, keyring: keyring} }

func (s *Store) Create(ctx context.Context, hash [32]byte, userID pgtype.UUID, tokens TokenSet, expires time.Time) error {
	raw, err := json.Marshal(tokens)
	if err != nil {
		return err
	}
	encrypted, err := s.keyring.Seal(raw)
	if err != nil {
		return err
	}
	_, err = s.queries.CreateSession(ctx, db.CreateSessionParams{IDHash: hash[:], UserID: userID, EncryptedTokens: []byte(encrypted), ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true}})
	return err
}

func (s *Store) Load(ctx context.Context, hash [32]byte) (Session, error) {
	row, err := s.queries.GetSession(ctx, hash[:])
	if err != nil {
		return Session{}, err
	}
	return s.decodeSession(row)
}

func (s *Store) LatestForUser(ctx context.Context, userID uuid.UUID) (Session, error) {
	var id pgtype.UUID
	if err := id.Scan(userID.String()); err != nil {
		return Session{}, err
	}
	row, err := s.queries.GetLatestSessionForUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, err
	}
	return s.decodeSession(row)
}

func (s *Store) decodeSession(row db.Session) (Session, error) {
	plain, err := s.keyring.Open(string(row.EncryptedTokens))
	if err != nil {
		return Session{}, err
	}
	var tokens TokenSet
	if err = json.Unmarshal(plain, &tokens); err != nil {
		return Session{}, err
	}
	return Session{IDHash: row.IDHash, UserID: uuidString(row.UserID), Tokens: tokens, ExpiresAt: row.ExpiresAt.Time, CreatedAt: row.CreatedAt.Time}, nil
}

func (s *Store) Touch(ctx context.Context, hash []byte, expires, before time.Time) error {
	return s.queries.TouchSession(ctx, db.TouchSessionParams{IDHash: hash, ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true}, UpdatedAt: pgtype.Timestamptz{Time: before, Valid: true}})
}
func (s *Store) UpdateTokens(ctx context.Context, hash []byte, tokens TokenSet) error {
	raw, err := json.Marshal(tokens)
	if err != nil {
		return err
	}
	encrypted, err := s.keyring.Seal(raw)
	if err != nil {
		return err
	}
	return s.queries.UpdateSessionTokens(ctx, db.UpdateSessionTokensParams{IDHash: hash, EncryptedTokens: []byte(encrypted)})
}
func (s *Store) Delete(ctx context.Context, hash []byte) error {
	return s.queries.DeleteSession(ctx, hash)
}
func (s *Store) DeleteExpired(ctx context.Context) error { return s.queries.DeleteExpiredSessions(ctx) }
func (s *Store) UpsertUser(ctx context.Context, subject, username, name, email string) (pgtype.UUID, error) {
	if username == "" {
		username = subject
	}
	u, err := s.queries.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: subject, Username: username, DisplayName: name, Email: email})
	return u.ID, err
}
func uuidString(value pgtype.UUID) string {
	if !value.Valid {
		return ""
	}
	b := value.Bytes
	return formatUUID(b)
}
func formatUUID(b [16]byte) string {
	const hex = "0123456789abcdef"
	out := make([]byte, 36)
	j := 0
	for i, v := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out[j] = '-'
			j++
		}
		out[j] = hex[v>>4]
		out[j+1] = hex[v&15]
		j += 2
	}
	return string(out)
}

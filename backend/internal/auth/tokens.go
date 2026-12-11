package auth

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
)

// ErrNoSession means the user has no usable server-side login session.
var ErrNoSession = errors.New("auth: no usable session")

// UserTokenProvider exposes the latest session token for work that resumes
// without a request context (for example, A2A task tracking).
type UserTokenProvider struct {
	mu    sync.RWMutex
	state *serverState
}

func NewUserTokenProvider() *UserTokenProvider { return &UserTokenProvider{} }

func (p *UserTokenProvider) setState(state *serverState) {
	p.mu.Lock()
	p.state = state
	p.mu.Unlock()
}

// TokenForUser returns an access token from the user's latest usable session,
// refreshing it when it expires within 60 seconds.
func (p *UserTokenProvider) TokenForUser(ctx context.Context, userID uuid.UUID) (string, error) {
	p.mu.RLock()
	state := p.state
	p.mu.RUnlock()
	if state == nil {
		return "", ErrNoSession
	}
	session, err := state.store.LatestForUser(ctx, userID)
	if err != nil {
		if errors.Is(err, ErrNoSession) {
			return "", ErrNoSession
		}
		return "", fmt.Errorf("load latest user session: %w", err)
	}
	if time.Until(session.Tokens.Expiry) < 60*time.Second {
		value, refreshErr, _ := state.refresh.Do(hex.EncodeToString(session.IDHash), func() (any, error) {
			hash, hashErr := hashArray(session.IDHash)
			if hashErr != nil {
				return nil, hashErr
			}
			return state.refreshSession(ctx, hash, session)
		})
		if refreshErr != nil {
			_ = state.store.Delete(ctx, session.IDHash)
			return "", ErrNoSession
		}
		session = value.(Session)
	}
	if session.Tokens.AccessToken == "" {
		return "", ErrNoSession
	}
	return session.Tokens.AccessToken, nil
}

func hashArray(value []byte) ([32]byte, error) {
	var out [32]byte
	if len(value) != len(out) {
		return out, errors.New("invalid session hash")
	}
	copy(out[:], value)
	return out, nil
}

package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"time"
)

const SessionCookieName = "__Host-harness_session"

// User is the application identity associated with a verified session.
type User struct {
	ID       string
	Subject  string
	Username string
	Name     string
	Email    string
	Roles    []string
	// ClientRoles are the roles from resource_access of the gateway client (HARNESS_GATEWAY_CLIENT), by client.
	ClientRoles map[string][]string
	IsAdmin     bool
}

type identityKey struct{}
type identity struct {
	user  User
	token func(context.Context) (string, error)
}

// FromContext returns the authenticated user, if present.
func FromContext(ctx context.Context) (User, bool) {
	value, ok := ctx.Value(identityKey{}).(identity)
	return value.user, ok
}

// AccessToken obtains a fresh access token for the current session.
func AccessToken(ctx context.Context) (string, error) {
	value, ok := ctx.Value(identityKey{}).(identity)
	if !ok || value.token == nil {
		return "", errors.New("no authenticated session")
	}
	return value.token(ctx)
}

// WithIdentity returns a context carrying the given user and token source, as the session middleware does.
// Listeners that authenticate callers themselves (the MCP endpoint verifies the caller's Keycloak JWT) use it
// to serve the same identity-aware services. token may be nil for identities that never call the gateway.
func WithIdentity(ctx context.Context, user User, token func(context.Context) (string, error)) context.Context {
	return context.WithValue(ctx, identityKey{}, identity{user: user, token: token})
}

// NewSessionID returns a cookie-safe random identifier and its database hash.
func NewSessionID() (string, [32]byte, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", [32]byte{}, err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), sha256.Sum256(raw[:]), nil
}

// HashSessionID validates a cookie identifier and returns the hash to look up.
func HashSessionID(id string) ([32]byte, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(id)
	if err != nil || len(raw) != 32 {
		return [32]byte{}, errors.New("invalid session ID")
	}
	return sha256.Sum256(raw), nil
}

// SessionCookie constructs the host-only cookie used for authenticated sessions.
func SessionCookie(id string, maxAge time.Duration) *http.Cookie {
	seconds := int(maxAge / time.Second)
	if maxAge < 0 {
		seconds = -1
	}
	return &http.Cookie{Name: SessionCookieName, Value: id, Path: "/", Secure: true,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: seconds}
}

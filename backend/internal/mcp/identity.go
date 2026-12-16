// Package mcp serves the platform-management MCP endpoint: a stateless streamable-HTTP MCP server on its own
// listener, exposed through AgentGateway's mcp listener in caller-token passthrough mode (operations guide 9.2).
// Every call acts as the calling user: the gateway forwards the user's validated Keycloak token, this module
// verifies it again, maps its subject to a harness user and serves the same services the web app uses.
//
// The tool surface is introspection (models, agents, MCP servers, access, usage, embedded docs), agent and team
// changes through the GitOps preview/open flow, and automation management. Approving approvals is deliberately
// not exposed: an agent approving its own paused calls would be an escalation loop.
package mcp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// errNoUser marks a Keycloak subject that has never signed in to the harness: the users table only knows
// subjects the login flow created, and every tool acts as a harness user.
var errNoUser = errors.New("no harness user for this subject")

// Users maps Keycloak subjects to harness users (DBUsers; tests stub it).
type Users interface {
	UserID(ctx context.Context, subject string) (uuid.UUID, error)
}

// DBUsers maps subjects through the users table, the credential hook's pattern (credentials/inject).
type DBUsers struct{ Queries *db.Queries }

// UserID returns the harness user of a Keycloak subject, or errNoUser.
func (u DBUsers) UserID(ctx context.Context, subject string) (uuid.UUID, error) {
	id, err := u.Queries.GetUserIDBySubject(ctx, subject)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errNoUser
	}
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.UUID(id.Bytes), nil
}

// tokenVerifier verifies a bearer token (oidc.IDTokenVerifier; tests stub it).
type tokenVerifier interface {
	Verify(ctx context.Context, rawToken string) (*oidc.IDToken, error)
}

// identityMiddleware authenticates each MCP request: bearer token in, harness identity on the request context.
// The gateway already validated the token and authorized the tool call against the user's roles; this is the
// server's own check, so a request that somehow reaches the listener without a valid user token still fails.
type identityMiddleware struct {
	verifier tokenVerifier
	users    Users
	settings auth.Settings
	logger   *slog.Logger
}

func (m *identityMiddleware) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer, ok := bearerToken(r)
		if !ok {
			unauthorized(w, "missing bearer token")
			return
		}
		idToken, err := m.verifier.Verify(r.Context(), bearer)
		if err != nil {
			unauthorized(w, "invalid token")
			return
		}
		var claims struct {
			PreferredUsername string `json:"preferred_username"`
			Name              string `json:"name"`
			Email             string `json:"email"`
			RealmAccess       struct {
				Roles []string `json:"roles"`
			} `json:"realm_access"`
			ResourceAccess map[string]struct {
				Roles []string `json:"roles"`
			} `json:"resource_access"`
		}
		if err := idToken.Claims(&claims); err != nil || idToken.Subject == "" {
			unauthorized(w, "invalid token claims")
			return
		}
		userID, err := m.users.UserID(r.Context(), idToken.Subject)
		switch {
		case errors.Is(err, errNoUser):
			unauthorized(w, "this Keycloak user has never signed in to the harness; sign in once in the web app first")
			return
		case err != nil:
			m.logger.Error("mcp: user lookup failed", "error", err)
			http.Error(w, "user lookup unavailable", http.StatusServiceUnavailable)
			return
		}
		// Roles exactly as the session middleware reads them: realm plus the app client's roles in Roles,
		// the gateway client's roles apart in ClientRoles, so Access evaluates the same claim paths.
		roles := append([]string{}, claims.RealmAccess.Roles...)
		roles = append(roles, claims.ResourceAccess[m.settings.ClientID].Roles...)
		user := auth.User{
			ID: userID.String(), Subject: idToken.Subject,
			Username: firstNonEmpty(claims.PreferredUsername, claims.Name, claims.Email, idToken.Subject),
			Name:     claims.Name, Email: claims.Email,
			Roles:       roles,
			ClientRoles: map[string][]string{m.settings.GatewayClient: claims.ResourceAccess[m.settings.GatewayClient].Roles},
			IsAdmin:     slices.Contains(roles, m.settings.AdminRole),
		}
		ctx := auth.WithIdentity(r.Context(), user, func(context.Context) (string, error) { return bearer, nil })
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// bearerToken extracts the Authorization bearer, the scheme MCP clients use.
func bearerToken(r *http.Request) (string, bool) {
	value := r.Header.Get("Authorization")
	scheme, token, ok := strings.Cut(value, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return "", false
	}
	return strings.TrimSpace(token), true
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// unauthorized answers 401 with the bearer challenge the MCP authorization spec expects.
func unauthorized(w http.ResponseWriter, message string) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, message, http.StatusUnauthorized)
}

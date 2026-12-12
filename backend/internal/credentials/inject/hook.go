// Package inject is the credential hook AgentGateway calls before every request to a user-mode MCP server
// (T25, contract in docs/spikes/s6.md). It answers with the calling user's upstream credential, which the
// gateway copies onto the call, or with the "not connected" refusal the chat turns into a Connect prompt.
package inject

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
)

// Store is what the hook needs of the credential store (*credentials.Service). Tests inject a failing one.
type Store interface {
	TokenFor(ctx context.Context, user uuid.UUID, mcpServer string) (string, credentials.State, error)
	Catalog() *credentials.Catalog
}

// ErrNoUser means the subject has no harness account (never signed in), so it cannot have credentials.
var ErrNoUser = errors.New("no such user")

// Users maps the gateway's Keycloak subject to the harness user.
type Users interface {
	UserID(ctx context.Context, subject string) (uuid.UUID, error)
}

// Modes reads each MCP server's credential mode ("agent" or "user") from the gateway config (access module).
type Modes func(ctx context.Context) (map[string]string, error)

// Request headers the gateway policy builds (examples/agentgateway/mcp/user-credential-github.yaml).
const (
	headerSecret = "X-Secret"
	headerSub    = "X-Sub"
	headerAzp    = "X-Azp"
	headerAct    = "X-Act"
	headerMethod = "X-Mcp-Method"
	headerTool   = "X-Mcp-Tool"
)

// Response headers the gateway reads.
const (
	// HeaderCacheTTL is the response-driven cache TTL (the policy's `responseMetadata.cache_ttl`).
	HeaderCacheTTL = "X-Cache-Ttl"
	// HeaderError is the machine-readable refusal reason T16 maps to a structured tool error.
	HeaderError = "X-Harness-Error"
)

// Config builds a Hook.
type Config struct {
	Store Store
	Users Users
	// Secret is the shared secret the gateway policy sends in x-secret.
	Secret string
	// PublicURL is the app origin, for the connect URL in refusals.
	PublicURL string
	// CacheTTL is how long the gateway may cache a grant; capped at credentials.MaxGrantTTL.
	CacheTTL time.Duration
	// Modes, when set, refuses servers that are not in user mode.
	Modes  Modes
	Logger *slog.Logger
}

// Hook serves GET|POST|DELETE /check/{server}: the gateway repeats the client's method (POST for MCP calls,
// GET for the event stream, DELETE to end a session), so the method is not checked.
type Hook struct {
	c          Config
	secretHash [32]byte
}

// New builds the hook. A blank secret is refused: without it anyone in the cluster could read tokens.
func New(c Config) (*Hook, error) {
	if c.Secret == "" {
		return nil, errors.New("the extAuth shared secret is required")
	}
	if c.Store == nil || c.Users == nil {
		return nil, errors.New("store and users are required")
	}
	if c.CacheTTL <= 0 || c.CacheTTL > credentials.MaxGrantTTL {
		c.CacheTTL = credentials.MaxGrantTTL
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return &Hook{c: c, secretHash: sha256.Sum256([]byte(c.Secret))}, nil
}

// Handler returns the hook's routes.
func (h *Hook) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/check/{server}", h.check)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	return mux
}

func (h *Hook) authorized(r *http.Request) bool {
	got := sha256.Sum256([]byte(r.Header.Get(headerSecret)))
	return subtle.ConstantTimeCompare(got[:], h.secretHash[:]) == 1
}

// reply writes a JSON answer. Every answer but a grant says "do not cache" so a user who just connected is not
// stuck on a cached refusal.
func reply(w http.ResponseWriter, status int, ttl time.Duration, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(HeaderCacheTTL, ttl.Round(time.Second).String())
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func (h *Hook) check(w http.ResponseWriter, r *http.Request) {
	defer func() {
		// Never let a bug become a 200: the gateway forwards the call when it gets one.
		if p := recover(); p != nil {
			h.c.Logger.Error("credential hook panic", "panic", fmt.Sprint(p))
			reply(w, http.StatusInternalServerError, 0, map[string]string{"error": "internal"})
		}
	}()
	if !h.authorized(r) {
		w.Header().Set(HeaderCacheTTL, "0s")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	server := r.PathValue("server")
	app, ok := h.c.Store.Catalog().ForServer(server)
	if !ok {
		reply(w, http.StatusNotFound, 0, map[string]string{"error": "unknown_server"})
		return
	}
	if h.c.Modes != nil {
		// The mode comes from the gateway config. If it cannot be read the guard is skipped: the policy that
		// calls this hook only exists on user-mode backends, and a lookup still needs the user's own token.
		if modes, err := h.c.Modes(r.Context()); err != nil {
			h.c.Logger.Debug("credential hook: modes unavailable", "error", err)
		} else if mode, known := modes[server]; known && mode != "user" {
			reply(w, http.StatusNotFound, 0, map[string]string{"error": "not_user_mode", "server": server})
			return
		}
	}
	sub := r.Header.Get(headerSub)
	if sub == "" {
		reply(w, http.StatusBadRequest, 0, map[string]string{"error": "missing_subject"})
		return
	}
	user, err := h.c.Users.UserID(r.Context(), sub)
	switch {
	case errors.Is(err, ErrNoUser):
		h.refuse(w, app, server, credentials.StateNotConnected)
		return
	case err != nil:
		h.fail(w, "user lookup failed", err, server)
		return
	}
	token, state, err := h.c.Store.TokenFor(r.Context(), user, server)
	if err != nil {
		h.fail(w, "credential lookup failed", err, server)
		return
	}
	if state != credentials.StateConnected || token == "" {
		h.refuse(w, app, server, state)
		return
	}
	// Only the Authorization header carries the credential. The response body is empty JSON.
	w.Header().Set("Authorization", app.Header(token))
	reply(w, http.StatusOK, h.c.CacheTTL, map[string]string{})
}

// refuse is the S6 "not connected" answer: 403, x-harness-error: not_connected (also for an expired token, the
// user's remedy is the same), and a body naming the server and where to connect.
func (h *Hook) refuse(w http.ResponseWriter, app credentials.App, server string, state credentials.State) {
	reason := "not_connected"
	if state == credentials.StateExpired {
		reason = "expired"
	}
	w.Header().Set(HeaderError, "not_connected")
	reply(w, http.StatusForbidden, 0, map[string]string{"error": "not_connected", "reason": reason, "server": server, "app": app.ID,
		"connect_url": h.connectURL(app.ID)})
}

func (h *Hook) connectURL(app string) string {
	return h.c.PublicURL + "/profile/apps?connect=" + url.QueryEscape(app)
}

// fail answers a store or database problem with a 500, which the gateway (FailClosed) passes on instead of
// forwarding the call. The error is logged without anything that could hold a token.
func (h *Hook) fail(w http.ResponseWriter, what string, err error, server string) {
	h.c.Logger.Error("credential hook: "+what, "server", server, "error", err)
	reply(w, http.StatusInternalServerError, 0, map[string]string{"error": "internal"})
}

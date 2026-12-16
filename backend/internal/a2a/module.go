package a2a

import (
	"context"
	"errors"
	"fmt"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

// Module wires the tracker into the application. After Register, Tracker and Gateway are available to
// other modules (chats T11, approvals T18, automations T19), which receive the *Module when composed.
//
// Settings (HARNESS_ prefix, optional _FILE variants):
//
//	GATEWAY_A2A_URL         AgentGateway A2A origin, e.g. https://a2a-gw.home.mirceanton.com (required in production)
//	A2A_PUSH_BASE_URL       public https origin of this app for push callbacks; empty disables StartLong
//	A2A_MAX_RUN_DURATION    longest a streamed run is followed before it is cancelled (default 30m)
//	A2A_LEASE               heartbeat lease for followed tasks (default 30s)
//	A2A_RECONCILE_INTERVAL  safety-net re-read of push-tracked and paused tasks (default 5m)
type Module struct {
	files       FileWriter
	onRunFailed func(context.Context, uuid.UUID, uuid.UUID, string, string) error
	onChatError func(context.Context, uuid.UUID, *harnessv1.ChatError)
	tokens      UserTokens
	observers   []Observer
	tracker     *Tracker
	gateway     *Gateway
}

// Option customises the module.
type Option func(*Module)

func WithFileWriter(files FileWriter) Option { return func(m *Module) { m.files = files } }

// WithUserTokens supplies per-user tokens for background work (T05's session store).
func WithUserTokens(t UserTokens) Option { return func(m *Module) { m.tokens = t } }

// WithRunFailed registers a callback for failed task transitions.
func WithRunFailed(fn func(context.Context, uuid.UUID, uuid.UUID, string, string) error) Option {
	return func(m *Module) { m.onRunFailed = fn }
}

// WithChatErrorHook registers a callback for the chat errors stored for runs (see Options.OnChatError).
func WithChatErrorHook(fn func(context.Context, uuid.UUID, *harnessv1.ChatError)) Option {
	return func(m *Module) { m.onChatError = fn }
}

// WithObserver registers an observer before the tracker starts.
func WithObserver(o Observer) Option { return func(m *Module) { m.observers = append(m.observers, o) } }

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "a2a" }

// Tracker returns the tracker; nil when the module is disabled (development without a gateway URL).
func (m *Module) Tracker() *Tracker { return m.tracker }

// Gateway returns the A2A gateway client; nil when disabled.
func (m *Module) Gateway() *Gateway { return m.gateway }

func duration(name string, def time.Duration) (time.Duration, error) {
	v, err := config.String(name)
	if err != nil || v == "" {
		return def, err
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("HARNESS_%s must be a positive duration", name)
	}
	return d, nil
}

func (m *Module) Register(ctx context.Context, d app.Deps, r *app.Registry) error {
	gwURL, err := config.String("GATEWAY_A2A_URL")
	if err != nil {
		return err
	}
	if gwURL == "" {
		if d.Config.Environment == "production" {
			return errors.New("HARNESS_GATEWAY_A2A_URL is required")
		}
		d.Logger.Warn("a2a disabled: HARNESS_GATEWAY_A2A_URL is not set")
		return nil
	}
	pushBase, err := config.String("A2A_PUSH_BASE_URL")
	if err != nil {
		return err
	}
	o := Options{PushBaseURL: pushBase, Tokens: m.tokens, Logger: d.Logger, OnRunFailed: m.onRunFailed, OnChatError: m.onChatError}
	for _, s := range []struct {
		name string
		dst  *time.Duration
	}{{"A2A_MAX_RUN_DURATION", &o.MaxRunDuration}, {"A2A_LEASE", &o.Lease}, {"A2A_RECONCILE_INTERVAL", &o.ReconcileInterval}} {
		if *s.dst, err = duration(s.name, 0); err != nil {
			return err
		}
	}
	if m.gateway, err = NewGateway(gwURL); err != nil {
		return err
	}
	o.Gateway, o.Store = m.gateway, NewStore(d.DB.Pool, d.DB.Queries)
	o.Files = m.files
	m.tracker = NewTracker(ctx, o)
	for _, ob := range m.observers {
		m.tracker.AddObserver(ob)
	}
	r.Route("POST /api/a2a/push/{token}", http.HandlerFunc(m.push), false)
	switch d.Mode {
	case "api":
		go func() {
			if err := m.tracker.Resume(ctx); err != nil {
				d.Logger.Warn("resume unfinished tasks", "error", err)
			}
			_ = m.tracker.RunSweeper(ctx)
		}()
	case "worker":
		r.Worker(func(ctx context.Context) error { return m.tracker.RunSweeper(ctx) })
	}
	return nil
}

// push is the public webhook Kagent calls (no session; the unguessable per-task token in the path is the secret,
// since Kagent rejects a token field in the push config, S1). Deployment must serve it over https from a name
// Kagent may reach: Kagent refuses http and private addresses unless push.allowHttp / allowPrivateNetworks are set.
func (m *Module) push(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if len(token) < 16 || len(token) > 128 {
		http.NotFound(w, r)
		return
	}
	_, _ = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, 64<<10))
	switch err := m.tracker.HandlePush(token); {
	case errors.Is(err, ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		http.Error(w, "try again", http.StatusInternalServerError) // non-2xx makes Kagent retry
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

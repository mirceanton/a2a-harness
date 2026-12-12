package inject

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/google/uuid"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
)

// Credentials is the store as the module uses it: lookups for the hook and checks for the reporter.
type Credentials interface {
	Store
	Tester
}

// Module serves the credential hook on its own listener and reports upstream 401s.
//
// Settings (HARNESS_ prefix, each also readable from <NAME>_FILE):
//
//	EXTAUTH_SECRET     shared secret the gateway policy sends in x-secret; without it the hook is off
//	EXTAUTH_ADDRESS    listen address of the hook, default :8082. A listener of its own, so the public
//	                   HTTPRoute (which forwards the API port) can never reach it
//	EXTAUTH_CACHE_TTL  how long the gateway may cache a grant, default and maximum 30s
//
// The credentials module must be registered before it.
type Module struct {
	creds    func() Credentials
	modes    Modes
	reporter *Reporter
}

// Option customises the module.
type Option func(*Module)

// WithCredentials supplies the store lazily (credentials.Module.Service; nil while the store is off).
func WithCredentials(f func() Credentials) Option { return func(m *Module) { m.creds = f } }

// WithModes supplies the MCP servers' credential modes from the gateway config (access.LazyModes).
func WithModes(f Modes) Option { return func(m *Module) { m.modes = f } }

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "credential-hook" }

// OnChatError is the a2a tracker's chat error hook (a2a.WithChatErrorHook). It does nothing before Register
// or while the store is off.
func (m *Module) OnChatError(ctx context.Context, owner uuid.UUID, e *harnessv1.ChatError) {
	if m.reporter != nil {
		m.reporter.OnChatError(ctx, owner, e)
	}
}

func (m *Module) Register(ctx context.Context, d app.Deps, _ *app.Registry) error {
	if m.creds == nil {
		return nil
	}
	store := m.creds()
	if store == nil {
		return nil // the credentials module already warned
	}
	m.reporter = NewReporter(store, d.Logger)
	if d.Mode != "api" {
		return nil
	}
	secret, err := config.String("EXTAUTH_SECRET")
	if err != nil {
		return err
	}
	if secret == "" {
		d.Logger.Warn("credential hook: off (HARNESS_EXTAUTH_SECRET is not set); user-mode MCP servers will fail closed")
		return nil
	}
	ttl, err := cacheTTL()
	if err != nil {
		return err
	}
	public, err := credentials.PublicURL()
	if err != nil {
		return err
	}
	addr, err := config.String("EXTAUTH_ADDRESS")
	if err != nil {
		return err
	}
	if addr == "" {
		addr = ":8082"
	}
	hook, err := New(Config{Store: store, Users: DBUsers{Queries: d.DB.Queries}, Secret: secret, PublicURL: public, CacheTTL: ttl,
		Modes: m.modes, Logger: d.Logger})
	if err != nil {
		return err
	}
	// Bind now so a port clash stops the start instead of leaving user-mode servers without credentials.
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("credential hook: %w", err)
	}
	srv := &http.Server{Handler: hook.Handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			d.Logger.Error("credential hook stopped", "error", err)
		}
	}()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	d.Logger.Info("credential hook listening", "address", ln.Addr().String())
	if m.modes != nil {
		go crossCheck(ctx, d.Logger, store.Catalog(), m.modes)
	}
	return nil
}

func cacheTTL() (time.Duration, error) {
	v, err := config.String("EXTAUTH_CACHE_TTL")
	if err != nil || v == "" {
		return credentials.MaxGrantTTL, err
	}
	ttl, err := time.ParseDuration(v)
	if err != nil || ttl <= 0 {
		return 0, errors.New("HARNESS_EXTAUTH_CACHE_TTL must be a positive duration")
	}
	return min(ttl, credentials.MaxGrantTTL), nil
}

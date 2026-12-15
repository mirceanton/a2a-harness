package mcp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/mirceanton/a2a-harness/backend/internal/access"
	"github.com/mirceanton/a2a-harness/backend/internal/agents"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/automations"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/usage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Module serves the platform-management MCP endpoint on its own listener.
//
// Settings (HARNESS_ prefix, each also readable from <NAME>_FILE):
//
//	MCP_ADDRESS  listen address, for example :8083; without it the endpoint is off. A listener of its own, so
//	             the public HTTPRoute (which forwards the API port) can never reach it; only AgentGateway's
//	             mcp listener should route to it (examples/agentgateway/mcp/harness-service.yaml)
//
// It reuses the auth module's OIDC settings and verifies the caller's Keycloak token itself (audience of
// HARNESS_GATEWAY_CLIENT), so it needs no shared secret: the token is the credential, in caller-token
// passthrough mode. Subjects that never signed in to the harness are refused.
type Module struct {
	agents      func() *agents.Service
	automations func() *automations.Service
	catalog     func() *catalog.Catalog
	pickers     catalog.Pickers
	access      func() *access.Service
}

// Option customises the module.
type Option func(*Module)

// WithAgents supplies the agent-change service lazily (agents.Module.Service).
func WithAgents(f func() *agents.Service) Option { return func(m *Module) { m.agents = f } }

// WithAutomations supplies the automations service lazily (automations.Module.Service).
func WithAutomations(f func() *automations.Service) Option {
	return func(m *Module) { m.automations = f }
}

// WithCatalog supplies the agent catalog lazily (catalog.Module.Catalog).
func WithCatalog(f func() *catalog.Catalog) Option { return func(m *Module) { m.catalog = f } }

// WithPickers supplies the model-chat model and MCP server lists (the generic chat module).
func WithPickers(p catalog.Pickers) Option { return func(m *Module) { m.pickers = p } }

// WithAccess supplies the Access service lazily (access.Lazy.Service).
func WithAccess(f func() *access.Service) Option { return func(m *Module) { m.access = f } }

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "mcp" }

func (m *Module) Register(ctx context.Context, d app.Deps, _ *app.Registry) error {
	if d.Mode != "api" {
		return nil
	}
	addr, err := config.String("MCP_ADDRESS")
	if err != nil {
		return err
	}
	if addr == "" {
		d.Logger.Info("mcp endpoint: off (HARNESS_MCP_ADDRESS is not set)")
		return nil
	}
	settings, err := auth.LoadSettings()
	if err != nil {
		return fmt.Errorf("mcp endpoint: %w", err)
	}
	provider, err := oidc.NewProvider(ctx, settings.Issuer)
	if err != nil {
		return fmt.Errorf("mcp endpoint: discover OIDC provider: %w", err)
	}
	// The gateway forwards the caller's token with the gateway client's audience; verify exactly that.
	verifier := provider.Verifier(&oidc.Config{ClientID: settings.GatewayClient})
	usageReport, err := usage.Configured(ctx, d.Config)
	if err != nil {
		return fmt.Errorf("mcp endpoint: configure usage: %w", err)
	}
	svc := services{
		agents: m.agents, automations: m.automations, catalog: m.catalog,
		pickers: m.pickers, access: m.access,
		usage: func() *usage.Service { return usageReport },
	}
	server := newServer(svc, d.Logger)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		// Stateless: every POST is self-contained, so any replica can serve any request and no session
		// affinity is needed. JSON responses keep the gateway's MCP proxying simple.
		Stateless: true, JSONResponse: true,
	})
	identity := &identityMiddleware{verifier: verifier, users: DBUsers{Queries: d.DB.Queries}, settings: settings, logger: d.Logger}
	// Bind now so a port clash stops the start instead of leaving the endpoint silently unreachable.
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("mcp endpoint: %w", err)
	}
	srv := &http.Server{Handler: identity.wrap(handler), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			d.Logger.Error("mcp endpoint stopped", "error", err)
		}
	}()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	d.Logger.Info("mcp endpoint listening", "address", ln.Addr().String())
	return nil
}

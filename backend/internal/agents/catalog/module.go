package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Module registers AgentService with the catalog behind ListAgents.
//
// Settings (HARNESS_ prefix, optional _FILE variants):
//
//	GATEWAY_A2A_URL     AgentGateway A2A origin for card fetches (same setting as the a2a module)
//	AGENT_NAMESPACES    comma-separated namespaces holding Kagent Agents (default ai-agents)
//	KUBECONFIG          optional path; in-cluster configuration is used when empty
//	A2A_CARD_TTL        how long a fetched card is reused (default 60s)
//
// The backend's service account needs list on agents.api.kagent.dev in those namespaces.
type Module struct {
	tokens   a2a.TokenSource
	handlers []connect.ServerInterceptor
	dynamic  dynamic.Interface
	catalog  *Catalog
	pickers  Pickers
	changes  func() Changes
}

// Option customises the module.
type Option func(*Module)

// WithTokenSource supplies the caller's access token from the request context. T05 wiring:
//
//	catalog.NewModule(catalog.WithTokenSource(auth.AccessToken), catalog.WithHandlerOptions(auth.Interceptor()))
func WithTokenSource(t a2a.TokenSource) Option { return func(m *Module) { m.tokens = t } }

// WithHandlerOptions adds Connect handler options such as the auth interceptor.
func WithHandlerOptions(o ...connect.ServerInterceptor) Option {
	return func(m *Module) { m.handlers = append(m.handlers, o...) }
}

// WithPickers serves ListModels and ListMcpServers from p (T17).
func WithPickers(p Pickers) Option { return func(m *Module) { m.pickers = p } }

// WithChanges serves the agent-change RPCs of AgentService (T28). The function is read per request because the
// providing module registers after this one and may be disabled (return nil).
func WithChanges(f func() Changes) Option { return func(m *Module) { m.changes = f } }

// WithDynamicClient replaces the Kubernetes client (tests).
func WithDynamicClient(c dynamic.Interface) Option { return func(m *Module) { m.dynamic = c } }

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "agent-catalog" }

// Catalog returns the catalog after Register (nil if the module is disabled), for chats to resolve agent names.
func (m *Module) Catalog() *Catalog { return m.catalog }

// Register builds the catalog in every mode (the worker resolves automation targets) and serves it in api mode.
// The worker is best-effort: without a gateway URL or Kubernetes access it runs without a catalog (automation runs
// then fail as "agents not available") instead of refusing to start.
func (m *Module) Register(_ context.Context, d app.Deps, r *app.Registry) error {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	gwURL, err := config.String("GATEWAY_A2A_URL")
	if err != nil {
		return err
	}
	if gwURL == "" && d.Config.Environment == "production" {
		if d.Mode != "api" {
			logger.Warn("agent catalog disabled in the worker: HARNESS_GATEWAY_A2A_URL is not set")
			return nil
		}
		return errors.New("HARNESS_GATEWAY_A2A_URL is required")
	}
	dyn := m.dynamic
	if dyn == nil {
		if dyn, err = kubeClient(); err != nil {
			if d.Config.Environment == "production" && d.Mode == "api" {
				return fmt.Errorf("kubernetes client: %w", err)
			}
			logger.Warn("agent catalog disabled: no Kubernetes configuration", "error", err)
			return nil
		}
	}
	var cfg Config
	cfg.Logger = d.Logger
	nsList, err := config.String("AGENT_NAMESPACES")
	if err != nil {
		return err
	}
	for _, ns := range strings.Split(nsList, ",") {
		if ns = strings.TrimSpace(ns); ns != "" {
			cfg.Namespaces = append(cfg.Namespaces, ns)
		}
	}
	if ttl, err := config.String("A2A_CARD_TTL"); err != nil {
		return err
	} else if ttl != "" {
		if cfg.CardTTL, err = time.ParseDuration(ttl); err != nil || cfg.CardTTL <= 0 {
			return errors.New("HARNESS_A2A_CARD_TTL must be a positive duration")
		}
	}
	var cards CardFetcher
	if gwURL != "" {
		gw, err := a2a.NewGateway(gwURL)
		if err != nil {
			return err
		}
		cards = gw
	}
	m.catalog = New(dyn, cards, cfg)
	if d.Mode != "api" {
		return nil
	}
	interceptor, err := otelconnect.NewServerInterceptor()
	if err != nil {
		return err
	}
	interceptors := append([]connect.ServerInterceptor{interceptor}, m.handlers...)
	svc := NewService(m.catalog, m.tokens, d.Config.Environment == "development")
	svc.pickers = m.pickers
	svc.changes = m.changes
	svc.attachmentsAvailable = func() bool { return r.AttachmentsAvailable }
	path := "/" + harnessv1connect.AgentServiceName + "/"
	h := server.ServiceHandler(interceptors, func(s *connect.Server) {
		harnessv1connect.RegisterAgentServiceHandler(s, svc)
	})
	return r.Service(path, h)
}

func kubeClient() (dynamic.Interface, error) {
	path, err := config.String("KUBECONFIG")
	if err != nil {
		return nil, err
	}
	var rc *rest.Config
	if path != "" {
		rc, err = clientcmd.BuildConfigFromFlags("", path)
	} else {
		rc, err = rest.InClusterConfig()
	}
	if err != nil {
		return nil, err
	}
	return dynamic.NewForConfig(rc)
}

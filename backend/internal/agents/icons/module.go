package icons

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Module registers GET /api/agents/{name}/icon.
//
// Settings (HARNESS_ prefix, optional _FILE variants):
//
//	AGENT_NAMESPACES   comma-separated namespaces holding Kagent Agents (default ai-agents)
//	KUBECONFIG         optional path; in-cluster configuration is used when empty
//	GATEWAY_A2A_URL    AgentGateway A2A origin, only used when a token source is wired
//	ICON_CACHE_TTL     how long fetched icon bytes are reused (default 1h)
//
// Auth: the route lives under /api/, so the server wraps it with the registry
// middleware automatically — once T05 registers its auth middleware, icons
// require sign-in with no change here. WithMiddleware additionally wraps the
// handler at registration time (the plain-HTTP counterpart of the catalog's
// WithHandlerOptions), for tests or an explicit auth wrapper. T05 wiring:
//
//	icons.NewModule(icons.WithTokenSource(auth.AccessToken), icons.WithMiddleware(auth.Middleware))
//
// WithTokenSource also enables the card-iconUrl source: cards are fetched
// through the gateway as the caller. Without it the chain starts at the CRD
// annotation (Kagent cards carry no iconUrl today, S4).
type Module struct {
	lookup     Lookup
	cards      catalog.CardFetcher
	tokens     a2a.TokenSource
	dynamic    dynamic.Interface
	middleware []server.Middleware
	fetcher    *fetcher // tests: resolver / IP-allowlist override
	cacheTTL   time.Duration
}

// Option customises the module.
type Option func(*Module)

// WithLookup shares an existing catalog (T10's module exposes Catalog());
// without it the module builds its own read-only catalog.
func WithLookup(l Lookup) Option { return func(m *Module) { m.lookup = l } }

// WithCardFetcher supplies the card source (a2a.Gateway implements it).
func WithCardFetcher(c catalog.CardFetcher) Option { return func(m *Module) { m.cards = c } }

// WithTokenSource supplies the caller's gateway token (T05: auth.AccessToken).
func WithTokenSource(t a2a.TokenSource) Option { return func(m *Module) { m.tokens = t } }

// WithDynamicClient replaces the Kubernetes client (tests).
func WithDynamicClient(c dynamic.Interface) Option { return func(m *Module) { m.dynamic = c } }

// WithMiddleware wraps the icon handler, first registered outermost.
func WithMiddleware(mw ...server.Middleware) Option {
	return func(m *Module) { m.middleware = append(m.middleware, mw...) }
}

// WithCacheTTL overrides the fetched-bytes TTL.
func WithCacheTTL(ttl time.Duration) Option { return func(m *Module) { m.cacheTTL = ttl } }

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "agent-icons" }

func (m *Module) Register(_ context.Context, d app.Deps, r *app.Registry) error {
	if d.Mode != "api" {
		return nil
	}
	lookup := m.lookup
	if lookup == nil {
		dyn := m.dynamic
		if dyn == nil {
			var err error
			if dyn, err = kubeClient(); err != nil {
				if d.Config.Environment == "production" {
					return fmt.Errorf("kubernetes client: %w", err)
				}
				d.Logger.Warn("agent icons disabled: no Kubernetes configuration", "error", err)
				return nil
			}
		}
		nsList, err := config.String("AGENT_NAMESPACES")
		if err != nil {
			return err
		}
		var namespaces []string
		for _, ns := range strings.Split(nsList, ",") {
			if ns = strings.TrimSpace(ns); ns != "" {
				namespaces = append(namespaces, ns)
			}
		}
		lookup = catalog.New(dyn, nil, catalog.Config{Namespaces: namespaces, Logger: d.Logger})
	}
	cards := m.cards
	if cards == nil && m.tokens != nil {
		gwURL, err := config.String("GATEWAY_A2A_URL")
		if err != nil {
			return err
		}
		if gwURL != "" {
			gw, err := a2a.NewGateway(gwURL)
			if err != nil {
				return err
			}
			cards = gw
		}
	}
	cfg := Config{Logger: d.Logger, CacheTTL: m.cacheTTL}
	if ttl, err := config.String("ICON_CACHE_TTL"); err != nil {
		return err
	} else if ttl != "" {
		if cfg.CacheTTL, err = time.ParseDuration(ttl); err != nil || cfg.CacheTTL <= 0 {
			return errors.New("HARNESS_ICON_CACHE_TTL must be a positive duration")
		}
	}
	svc := NewService(lookup, cards, m.tokens, cfg)
	if m.fetcher != nil {
		svc.fetch = m.fetcher
	}
	h := svc.Handler()
	for i := len(m.middleware) - 1; i >= 0; i-- {
		h = m.middleware[i](h)
	}
	// Middleware is applied automatically because the pattern contains /api/
	// (server.go); T05's auth middleware wraps it once registered.
	r.Route("GET /api/agents/{name}/icon", h, false)
	return nil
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

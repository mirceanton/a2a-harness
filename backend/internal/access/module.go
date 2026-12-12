package access

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

// Module is the access feature module. It is deliberately NOT registered in
// modules.All() yet: T05 owns the one ProfileService handler, and wiring
// Access needs its identity func. After T05 merges, the profile module calls
// RegisterAccess (or NewService) and delegates ListAccess — one line.
type Module struct {
	Identity Identity    // T05: roles from auth.FromContext(ctx).
	Agents   AgentLister // T10: the agent/team catalog; optional.
}

func (Module) Name() string { return "access" }

func (m Module) Register(ctx context.Context, d app.Deps, r *app.Registry) error {
	if d.Mode != "api" {
		return nil // Access is an api concern; no worker work.
	}
	_, err := RegisterAccess(ctx, d, r, m.Identity, m.Agents)
	return err
}

// RegisterAccess is the wiring point T05/T33 use: it builds the Service from
// the cluster config (in-cluster, or HARNESS_KUBECONFIG in development),
// registers a readiness check for policy readability, and returns the Service
// so the ProfileService handler can delegate:
//
//	svc, err := access.RegisterAccess(ctx, d, r, identityFromAuth, catalog)
//	// in the ProfileService handler:
//	func (h profileHandler) ListAccess(ctx context.Context, req *connect.Request[harnessv1.ListAccessRequest]) (*connect.Response[harnessv1.ListAccessResponse], error) {
//	    resp, err := svc.ListAccess(ctx, req.Msg)
//	    return connect.NewResponse(resp), err
//	}
//
// Nothing else is registered: no Connect service, no routes.
func RegisterAccess(ctx context.Context, d app.Deps, r *app.Registry, identity Identity, agents AgentLister, opts ...Option) (*Service, error) {
	var cfg serviceConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	reader := cfg.reader
	if reader == nil {
		kubeconfig, err := config.String("KUBECONFIG")
		if err != nil {
			return nil, fmt.Errorf("access: %w", err)
		}
		reader, err = NewClusterReader(kubeconfig)
		if err != nil {
			return nil, fmt.Errorf("access: %w", err)
		}
	}
	all := append([]Option{WithLogger(d.Logger), WithAgentLister(agents)}, opts...)
	svc, err := NewService(reader, identity, all...)
	if err != nil {
		return nil, err
	}
	r.Readiness(svc.Readiness)
	return svc, nil
}

// LazyModes returns a reader of MCP credential modes that connects to the cluster on first use and retries
// after a failure (the API may start before the cluster is reachable, and development has no cluster).
func LazyModes(logger *slog.Logger) func(context.Context) (map[string]string, error) {
	var mu sync.Mutex
	var svc *Service
	return func(ctx context.Context) (map[string]string, error) {
		mu.Lock()
		defer mu.Unlock()
		if svc == nil {
			kubeconfig, err := config.String("KUBECONFIG")
			if err != nil {
				return nil, err
			}
			reader, err := NewClusterReader(kubeconfig)
			if err != nil {
				return nil, fmt.Errorf("access: %w", err)
			}
			if svc, err = NewService(reader, func(context.Context) ([]string, bool) { return nil, false }, WithLogger(logger)); err != nil {
				return nil, err
			}
		}
		return svc.CredentialModes(ctx)
	}
}

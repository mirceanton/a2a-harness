package access

import (
	"context"
	"log/slog"
	"sync"

	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

// Lazy builds the Access Service on first use and retries after a failure: the API may start before the
// cluster is reachable, and development has no cluster. The service reads the AgentGateway policies with the
// pod's service account (or HARNESS_KUBECONFIG in development).
type Lazy struct {
	identity Identity
	clients  ClientRoles
	agents   func() AgentLister
	logger   *slog.Logger

	mu  sync.Mutex
	svc *Service
}

// NewLazy returns the lazily built Service. agents resolves the catalog per call and may return nil.
func NewLazy(logger *slog.Logger, identity Identity, clients ClientRoles, agents func() AgentLister) *Lazy {
	return &Lazy{identity: identity, clients: clients, agents: agents, logger: logger}
}

// Service returns the Access service, or nil when the cluster configuration cannot be loaded yet.
func (l *Lazy) Service() *Service {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.svc != nil {
		return l.svc
	}
	kubeconfig, err := config.String("KUBECONFIG")
	if err != nil {
		l.logger.Warn("access: cluster configuration unavailable", "error", err)
		return nil
	}
	reader, err := NewClusterReader(kubeconfig)
	if err != nil {
		l.logger.Warn("access: cannot read the gateway policies", "error", err)
		return nil
	}
	svc, err := NewService(reader, l.identity, WithLogger(l.logger), WithAgentLister(lazyAgents{l.agents}), WithClientRoles(l.clients))
	if err != nil {
		l.logger.Warn("access: service unavailable", "error", err)
		return nil
	}
	l.svc = svc
	return svc
}

// lazyAgents resolves the catalog on each call; without one the agents category is empty.
type lazyAgents struct{ get func() AgentLister }

func (a lazyAgents) ListAgents(ctx context.Context) ([]CatalogAgent, error) {
	if a.get != nil {
		if l := a.get(); l != nil {
			return l.ListAgents(ctx)
		}
	}
	return nil, nil
}

// Package app composes independently owned backend modules.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
	"golang.org/x/sync/errgroup"
)

type Deps struct {
	Config *config.Config
	Logger *slog.Logger
	DB     *database.Database
	Mode   string
	// Jobs is the shared worker/job registry. Populated with a
	// *worker.Registry before module registration; modules
	// register job workers and periodic jobs on it during their
	// Register phase. The worker module (last in modules.All())
	// builds the River client from all registrations.
	Jobs *worker.Registry
}
type Module interface {
	Name() string
	Register(context.Context, Deps, *Registry) error
}
type Runner func(context.Context) error

// Registry is populated during startup, before requests and workers begin.
type Registry struct {
	options server.Options
	workers []Runner
	// AttachmentsAvailable is set by the attachments module during registration.
	AttachmentsAvailable bool
}

func NewRegistry(d Deps) *Registry {
	return &Registry{options: server.Options{Ping: d.DB.Pool.Ping, Logger: d.Logger, Services: make(map[string]http.Handler)}}
}
func (r *Registry) Service(path string, handler http.Handler) error {
	if !strings.HasPrefix(path, "/harness.v1.") || handler == nil {
		return fmt.Errorf("invalid service %q", path)
	}
	if _, exists := r.options.Services[path]; exists {
		return fmt.Errorf("duplicate service %q", path)
	}
	r.options.Services[path] = handler
	return nil
}

// Route uses a full path. API routes always use middleware; other routes opt in.
func (r *Registry) Route(path string, handler http.Handler, useMiddleware bool) {
	r.options.Routes = append(r.options.Routes, server.Route{Pattern: path, Handler: handler, UseMiddleware: useMiddleware})
}

// Middleware executes in registration order, first registered outermost.
func (r *Registry) Middleware(m server.Middleware) {
	r.options.Middleware = append(r.options.Middleware, m)
}
func (r *Registry) Readiness(c server.Check)         { r.options.Checks = append(r.options.Checks, c) }
func (r *Registry) Worker(run Runner)                { r.workers = append(r.workers, run) }
func (r *Registry) Handler(mode string) http.Handler { return server.New(mode, r.options) }
func (r *Registry) Register(ctx context.Context, d Deps, modules []Module) error {
	for _, m := range modules {
		if err := m.Register(ctx, d, r); err != nil {
			return fmt.Errorf("register module %s: %w", m.Name(), err)
		}
	}
	return nil
}

// RunWorkers blocks until every worker exits; any error cancels its peers.
func (r *Registry) RunWorkers(ctx context.Context) error {
	group, ctx := errgroup.WithContext(ctx)
	for _, run := range r.workers {
		group.Go(func() error { return run(ctx) })
	}
	return group.Wait()
}

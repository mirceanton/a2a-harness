package approvals

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	a2ahttp "github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

// Module wires approvals into the application. It must be registered before the a2a module and passed to
// a2a.WithObserver: pauses are noticed through the tracker's observer, and the observer is live from the
// first update the tracker sees.
//
// Settings (HARNESS_ prefix):
//
//	APPROVAL_TTL  how long an approval waits for its owner before it is rejected as expired (default 24h)
type Module struct {
	responder func() Responder
	identity  IdentityFunc
	notifier  Notifier
	handlers  []connect.ServerInterceptor
	runs      func() Runs
	svc       atomic.Pointer[Service]
}

// Option customises the module.
type Option func(*Module)

// WithResponder supplies the tracker lazily; it may return nil while a2a is disabled.
func WithResponder(f func() Responder) Option { return func(m *Module) { m.responder = f } }

// WithIdentity supplies the caller's identity (T05 wiring).
func WithIdentity(f IdentityFunc) Option { return func(m *Module) { m.identity = f } }

// WithNotifier plugs in notifications for new approvals (T20). Nil means none.
func WithNotifier(n Notifier) Option { return func(m *Module) { m.notifier = n } }

// WithHandlerOptions adds Connect handler options such as the auth interceptor.
func WithHandlerOptions(o ...connect.ServerInterceptor) Option {
	return func(m *Module) { m.handlers = append(m.handlers, o...) }
}

// WithRuns serves InboxService's ListRuns and CancelRun through the automations module (T22); resolved per call.
func WithRuns(f func() Runs) Option { return func(m *Module) { m.runs = f } }

// Service returns the approval service once the module is registered, for the automations' read-only policy.
func (m *Module) Service() *Service { return m.svc.Load() }

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "approvals" }

// TaskUpdated implements a2a.Observer by forwarding to the service once the module is registered.
func (m *Module) TaskUpdated(ctx context.Context, info a2ahttp.TaskInfo) {
	if s := m.svc.Load(); s != nil {
		s.TaskUpdated(ctx, info)
	}
}

func (m *Module) Register(_ context.Context, d app.Deps, r *app.Registry) error {
	ttl := DefaultTTL
	if v, err := config.String("APPROVAL_TTL"); err != nil {
		return err
	} else if v != "" {
		if ttl, err = time.ParseDuration(v); err != nil || ttl <= 0 {
			return errors.New("HARNESS_APPROVAL_TTL must be a positive duration")
		}
	}
	svc := New(Config{Pool: d.DB.Pool, Responder: m.responder, Notifier: m.notifier, TTL: ttl, Logger: d.Logger})
	m.svc.Store(svc)
	worker.RegisterWorker(d.Jobs, &ExpireWorker{svc: svc})
	d.Jobs.RegisterPeriodic(expirePeriodic())
	if d.Mode != "api" {
		return nil
	}
	interceptor, err := otelconnect.NewServerInterceptor()
	if err != nil {
		return err
	}
	interceptors := append([]connect.ServerInterceptor{interceptor}, m.handlers...)
	path := "/" + harnessv1connect.InboxServiceName + "/"
	h := server.ServiceHandler(interceptors, func(s *connect.Server) {
		harnessv1connect.RegisterInboxServiceHandler(s, &handler{svc: svc, identity: m.identity, runs: m.runs})
	})
	return r.Service(path, h)
}

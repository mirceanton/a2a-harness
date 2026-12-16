package automations

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
	"github.com/google/uuid"

	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/approvals"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

// Module wires automations into the application.
//
// Settings (HARNESS_ prefix):
//
//	PUBLIC_URL        public app origin, used in webhook URLs (defaults to the origin of OIDC_REDIRECT_URL)
//	SESSION_KEY       also encrypts the webhook secrets (the auth module's keyring)
//
// It is built before the approvals module (which serves InboxService and delegates ListRuns and CancelRun to
// Runs) and registered after the a2a module (whose tracker it observes and runs agents through).
type Module struct {
	identity    IdentityFunc
	handlers    []connect.ServerInterceptor
	tracker     func() *a2a.Tracker
	agents      func() Agents
	approvals   func() *approvals.Service
	tokens      Tokens
	notifier    Notifier
	connections func() Connections
	keyring     func() (Sealer, error)
	checkTarget func(namespace, name string) error
	svc         *Service
}

// Option customises the module.
type Option func(*Module)

// WithIdentity supplies the caller's identity (T05 wiring).
func WithIdentity(f IdentityFunc) Option { return func(m *Module) { m.identity = f } }

// WithHandlerOptions adds Connect handler options such as the auth interceptor.
func WithHandlerOptions(o ...connect.ServerInterceptor) Option {
	return func(m *Module) { m.handlers = append(m.handlers, o...) }
}

// WithTracker supplies the tracker lazily; it may return nil while a2a is disabled.
func WithTracker(f func() *a2a.Tracker) Option { return func(m *Module) { m.tracker = f } }

// WithAgents supplies the agent catalog lazily.
func WithAgents(f func() Agents) Option { return func(m *Module) { m.agents = f } }

// WithApprovals supplies the approval service for the read-only policy.
func WithApprovals(f func() *approvals.Service) Option { return func(m *Module) { m.approvals = f } }

// WithTokens supplies the owners' tokens for runs without a request (auth.UserTokenProvider).
func WithTokens(t Tokens) Option { return func(m *Module) { m.tokens = t } }

// WithNotifier plugs in notifications (notify.Service).
func WithNotifier(n Notifier) Option { return func(m *Module) { m.notifier = n } }

// WithConnections plugs in the connected-apps pre-flight check; read per run because the credentials module may be disabled.
func WithConnections(f func() Connections) Option { return func(m *Module) { m.connections = f } }

// WithKeyring supplies the keyring for webhook secrets (auth.ConfiguredKeyring).
func WithKeyring(f func() (Sealer, error)) Option { return func(m *Module) { m.keyring = f } }

// WithTargetCheck refuses targets that cannot run automations (the generic agent: generic.CheckAutomationTarget).
func WithTargetCheck(f func(namespace, name string) error) Option {
	return func(m *Module) { m.checkTarget = f }
}

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "automations" }

// Service returns the automations service after Register (nil before). The MCP module serves tools on it.
func (m *Module) Service() *Service { return m.svc }

// Runs serves InboxService's ListRuns and CancelRun; nil before Register. Pass it to approvals.WithRuns.
func (m *Module) Runs() approvals.Runs {
	if m.svc == nil {
		return nil
	}
	return &Runs{svc: m.svc, identity: m.identity}
}

// ApprovalNotifier wraps the approval notifier so the approvals of a read-only or auto-approve run, which
// are settled at once, do not notify their owner.
func (m *Module) ApprovalNotifier(inner approvals.Notifier) approvals.Notifier {
	return quietNotifier{inner: inner, m: m}
}

type quietNotifier struct {
	inner approvals.Notifier
	m     *Module
}

func (n quietNotifier) ApprovalNeeded(ctx context.Context, owner, approval, thread uuid.UUID, title string) error {
	if n.m.svc != nil && n.m.svc.AutoDecidedThread(ctx, thread) {
		return nil
	}
	return n.inner.ApprovalNeeded(ctx, owner, approval, thread, title)
}

func (m *Module) Register(_ context.Context, d app.Deps, r *app.Registry) error {
	origin, err := publicURL()
	if err != nil {
		return err
	}
	cfg := Config{Pool: d.DB.Pool, Jobs: d.Jobs, Agents: m.agents, Tokens: m.tokens, Notifier: m.notifier, Connections: m.connections, CheckTarget: m.checkTarget,
		PublicURL: origin, Logger: d.Logger}
	cfg.Runner = func() Runner {
		if m.tracker != nil {
			if t := m.tracker(); t != nil {
				return t
			}
		}
		return nil
	}
	cfg.Approvals = func() Approvals {
		if m.approvals != nil {
			if s := m.approvals(); s != nil {
				return s
			}
		}
		return nil
	}
	if m.keyring != nil {
		if cfg.Sealer, err = m.keyring(); err != nil {
			d.Logger.Warn("automations: webhook secrets are off (no encryption key)", "error", err)
			cfg.Sealer = nil
		}
	}
	m.svc = New(cfg)
	if m.tracker != nil {
		if t := m.tracker(); t != nil {
			t.AddObserver(m.svc)
		}
	}
	// Workers are registered in every mode: the API inserts run and policy jobs and River checks the kinds.
	worker.RegisterWorker(d.Jobs, &RunWorker{svc: m.svc})
	worker.RegisterWorker(d.Jobs, &PolicyWorker{svc: m.svc})
	worker.RegisterWorker(d.Jobs, &ScheduleWorker{svc: m.svc})
	d.Jobs.RegisterPeriodic(schedulePeriodic(ScheduleInterval))
	if d.Mode != "api" {
		return nil
	}
	// Machine senders (Alertmanager) send no Origin; the webhook authenticates by secret, not by browser session.
	if err := auth.ExemptCSRFRoute(http.MethodPost, "/api/automations/{id}/webhook"); err != nil {
		return err
	}
	r.Route("POST /api/automations/{id}/webhook", http.HandlerFunc(m.svc.ServeWebhook), false)
	interceptor, err := otelconnect.NewServerInterceptor()
	if err != nil {
		return err
	}
	interceptors := append([]connect.ServerInterceptor{interceptor}, m.handlers...)
	path := "/" + harnessv1connect.AutomationServiceName + "/"
	h := server.ServiceHandler(interceptors, func(s *connect.Server) {
		harnessv1connect.RegisterAutomationServiceHandler(s, &handler{svc: m.svc, identity: m.identity})
	})
	return r.Service(path, h)
}

// publicURL is HARNESS_PUBLIC_URL, or the origin of the OIDC redirect URL.
func publicURL() (string, error) {
	origin, err := config.String("PUBLIC_URL")
	if err != nil {
		return "", err
	}
	if origin == "" {
		redirect, err := config.String("OIDC_REDIRECT_URL")
		if err != nil {
			return "", err
		}
		if u, e := url.Parse(redirect); e == nil && u.Host != "" {
			origin = u.Scheme + "://" + u.Host
		}
	}
	if origin != "" && !strings.HasPrefix(origin, "http") {
		return "", errors.New("HARNESS_PUBLIC_URL must be an http(s) origin")
	}
	return strings.TrimRight(origin, "/"), nil
}

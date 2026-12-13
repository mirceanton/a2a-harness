package credentials

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
	"github.com/riverqueue/river"

	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

// Module wires the credential store and ConnectedAppService into the application.
//
// Settings (HARNESS_ prefix, each also readable from <NAME>_FILE):
//
//	CREDENTIALS_KEY       base64 32-byte key-encryption key; without it the store is off and the RPCs answer
//	                      FailedPrecondition. Not the session key: rotating sessions must not lose tokens.
//	CREDENTIALS_KEY_OLD   space-separated older keys, still used to unwrap until the re-wrap job has run
//	CONNECTED_APPS        the catalog YAML (see ParseCatalog); use CONNECTED_APPS_FILE for a mounted ConfigMap
//	CONNECTED_APP_<ID>_CLIENT_ID / _CLIENT_SECRET   the OAuth client of an OAUTH app (ID upper-cased, - as _)
//	PUBLIC_URL            app origin for the OAuth redirect (defaults to the origin of OIDC_REDIRECT_URL)
type Module struct {
	identity IdentityFunc
	handlers []connect.ServerInterceptor
	require  func(http.Handler) http.Handler
	svc      *Service
}

// Option customises the module.
type Option func(*Module)

// WithIdentity supplies the caller's user ID (T05 wiring).
func WithIdentity(f IdentityFunc) Option { return func(m *Module) { m.identity = f } }

// WithHandlerOptions adds Connect handler options such as the auth interceptor.
func WithHandlerOptions(o ...connect.ServerInterceptor) Option {
	return func(m *Module) { m.handlers = append(m.handlers, o...) }
}

// WithRequire protects the OAuth callback route (auth.Require).
func WithRequire(f func(http.Handler) http.Handler) Option { return func(m *Module) { m.require = f } }

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "credentials" }

// Service is the store for T25's credential hook; nil before Register, and nil when the store is not configured.
func (m *Module) Service() *Service { return m.svc }

func (m *Module) Register(_ context.Context, d app.Deps, r *app.Registry) error {
	cat, err := loadCatalog()
	if err != nil {
		return err
	}
	keys, err := loadKeyring()
	if err != nil {
		return err
	}
	if keys == nil {
		d.Logger.Warn("credentials: the store is off (HARNESS_CREDENTIALS_KEY is not set)")
	} else {
		public, err := PublicURL()
		if err != nil {
			return err
		}
		for _, a := range cat.apps {
			if a.Type == TypeOAuth && (a.clientID == "" || a.clientSecret == "") {
				d.Logger.Warn("credentials: OAuth client is not configured; connecting is off for this app", "app", a.ID)
			}
		}
		m.svc = New(Config{Pool: d.DB.Pool, Keys: keys, Catalog: cat, PublicURL: public, Logger: d.Logger})
		// Registered in every mode: the API and the worker must agree on River's job kinds.
		worker.RegisterWorker(d.Jobs, &RewrapWorker{svc: m.svc})
		d.Jobs.RegisterPeriodic(river.NewPeriodicJob(river.PeriodicInterval(RewrapInterval),
			func() (river.JobArgs, *river.InsertOpts) { return RewrapArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true}))
	}
	if d.Mode != "api" {
		return nil
	}
	if m.svc != nil && m.identity != nil {
		route := m.svc.CallbackHandler(m.identity)
		if m.require != nil {
			route = m.require(route)
		}
		r.Route("GET "+CallbackPath, route, false)
	}
	interceptor, err := otelconnect.NewServerInterceptor()
	if err != nil {
		return err
	}
	interceptors := append([]connect.ServerInterceptor{interceptor}, m.handlers...)
	path := "/" + harnessv1connect.ConnectedAppServiceName + "/"
	h := server.ServiceHandler(interceptors, func(s *connect.Server) {
		harnessv1connect.RegisterConnectedAppServiceHandler(s, &handler{svc: m.svc, identity: m.identity})
	})
	return r.Service(path, h)
}

// RewrapInterval is how often records are checked for an outdated KEK.
const RewrapInterval = 6 * time.Hour

// RewrapArgs is the periodic KEK re-wrap job.
type RewrapArgs struct{}

func (RewrapArgs) Kind() string { return "credentials.rewrap" }

// RewrapWorker moves credentials to the active KEK after a rotation.
type RewrapWorker struct {
	river.WorkerDefaults[RewrapArgs]
	svc *Service
}

func (w *RewrapWorker) Work(ctx context.Context, _ *river.Job[RewrapArgs]) error {
	n, err := w.svc.Rewrap(ctx)
	if n > 0 {
		w.svc.log.Info("credentials: records re-wrapped with the active key", "count", n)
	}
	return err
}

// loadKeyring returns nil when no key is configured.
func loadKeyring() (*Keyring, error) {
	key, err := config.String("CREDENTIALS_KEY")
	if err != nil || key == "" {
		return nil, err
	}
	old, err := config.String("CREDENTIALS_KEY_OLD")
	if err != nil {
		return nil, err
	}
	k, err := NewKeyring(key, strings.Fields(old)...)
	if err != nil {
		return nil, fmt.Errorf("HARNESS_CREDENTIALS_KEY(_OLD): %w", err)
	}
	return k, nil
}

// loadCatalog reads the catalog and each OAuth app's client from the environment.
func loadCatalog() (*Catalog, error) {
	src, err := config.String("CONNECTED_APPS")
	if err != nil {
		return nil, err
	}
	cat, err := ParseCatalog([]byte(src))
	if err != nil {
		return nil, err
	}
	for i := range cat.apps {
		a := &cat.apps[i]
		prefix := "CONNECTED_APP_" + strings.ToUpper(strings.ReplaceAll(a.ID, "-", "_"))
		if a.clientID, err = config.String(prefix + "_CLIENT_ID"); err != nil {
			return nil, err
		}
		if a.clientSecret, err = config.String(prefix + "_CLIENT_SECRET"); err != nil {
			return nil, err
		}
	}
	return cat, nil
}

// PublicURL is HARNESS_PUBLIC_URL, or the origin of the OIDC redirect URL.
func PublicURL() (string, error) {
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

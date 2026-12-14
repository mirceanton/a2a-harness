package chats

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
)

// Module registers ChatService. It takes the a2a and catalog modules, which must be registered before it,
// and reads their tracker and catalog when a request arrives.
type Module struct {
	a2a         *a2a.Module
	catalog     *catalog.Module
	identity    IdentityFunc
	models      ModelChatSender
	attachments AttachmentResolver
	connections func() Connections
	titles      func() TitleRegenerator
	handlers    []connect.ServerInterceptor
}

// Option customises the module.
type Option func(*Module)

// WithIdentity supplies the caller's identity (T05 wiring:
// func(ctx) (Identity, error) built from auth.FromContext and auth.AccessToken).
func WithIdentity(f IdentityFunc) Option { return func(m *Module) { m.identity = f } }

// WithHandlerOptions adds Connect handler options such as the auth interceptor.
func WithHandlerOptions(o ...connect.ServerInterceptor) Option {
	return func(m *Module) { m.handlers = append(m.handlers, o...) }
}

// WithModelChatSender plugs in model chats (T17).
func WithModelChatSender(s ModelChatSender) Option { return func(m *Module) { m.models = s } }

// WithAttachmentResolver plugs in attachment resolution (T13).
func WithAttachmentResolver(r AttachmentResolver) Option {
	return func(m *Module) { m.attachments = r }
}

// WithConnections plugs in the connected-apps pre-flight check; the function is read per request because the
// credentials module may be disabled.
func WithConnections(f func() Connections) Option { return func(m *Module) { m.connections = f } }

// WithTitles overrides the configured generator for explicit history actions.
func WithTitles(f func() TitleRegenerator) Option { return func(m *Module) { m.titles = f } }

// NewModule creates the module.
func NewModule(a *a2a.Module, c *catalog.Module, opts ...Option) *Module {
	m := &Module{a2a: a, catalog: c}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "chats" }

func (m *Module) Register(ctx context.Context, d app.Deps, r *app.Registry) error {
	if d.Mode != "api" {
		return nil
	}
	if d.Config.DatabaseURL == "" {
		return errors.New("chats: database URL is required for the event listener")
	}
	h := newHub(d.Config.DatabaseURL, d.Logger)
	go h.run(ctx)
	generator, err := loadTitleGenerator()
	if err != nil {
		d.Logger.Warn("automatic chat titles disabled", "error", err)
	}
	svc := New(Config{
		AutoTitles: newTitles(ctx, d.DB.Queries, generator, d.Logger, m.identity),
		Pool:       d.DB.Pool, Identity: m.identity, Models: m.models, Attachments: m.attachments, Connections: m.connections, Titles: m.titles,
		Agents: func() Agents {
			if c := m.catalog.Catalog(); c != nil {
				return c
			}
			return nil
		},
		Runner: func() Runner {
			if t := m.a2a.Tracker(); t != nil {
				return t
			}
			return nil
		},
	}, h)
	interceptor, err := otelconnect.NewServerInterceptor()
	if err != nil {
		return err
	}
	interceptors := append([]connect.ServerInterceptor{interceptor}, m.handlers...)
	path := "/" + harnessv1connect.ChatServiceName + "/"
	handler := server.ServiceHandler(interceptors, func(s *connect.Server) {
		harnessv1connect.RegisterChatServiceHandler(s, svc)
	})
	return r.Service(path, handler)
}

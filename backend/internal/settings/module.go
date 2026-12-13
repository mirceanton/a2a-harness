package settings

import (
	"context"

	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/voice"
)

// Module builds the settings Service. It registers no routes: the single ProfileService handler (auth) calls it.
type Module struct {
	models    func(context.Context) []*harnessv1.Model
	connected func(context.Context, uuid.UUID) ([]string, error)
	voice     func(context.Context) voice.Capabilities
	service   *Service
}

// Option configures the module.
type Option func(*Module)

// WithModels supplies the models a user may pick as default (the generic chat allowlist).
func WithModels(f func(context.Context) []*harnessv1.Model) Option {
	return func(m *Module) { m.models = f }
}

// WithConnected supplies the channels that can reach a user now (notify.Service.Connected).
func WithConnected(f func(context.Context, uuid.UUID) ([]string, error)) Option {
	return func(m *Module) { m.connected = f }
}

// WithVoice supplies the deployment's speech options.
func WithVoice(f func(context.Context) voice.Capabilities) Option {
	return func(m *Module) { m.voice = f }
}

// NewModule creates the module.
func NewModule(opts ...Option) *Module {
	m := &Module{
		models:    func(context.Context) []*harnessv1.Model { return nil },
		connected: func(context.Context, uuid.UUID) ([]string, error) { return nil, nil },
		voice:     func(context.Context) voice.Capabilities { return voice.Capabilities{} },
	}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*Module) Name() string { return "settings" }

func (m *Module) Register(_ context.Context, d app.Deps, _ *app.Registry) error {
	if d.Mode == "api" {
		m.service = &Service{pool: d.DB.Pool, queries: d.DB.Queries, models: m.models, connected: m.connected, voice: m.voice}
	}
	return nil
}

// Service returns the service once registered (nil in worker mode).
func (m *Module) Service() *Service { return m.service }

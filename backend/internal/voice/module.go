package voice

import (
	"context"
	"net/http"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
)

type Module struct {
	resolver *resolver
}

func (*Module) Name() string { return "voice" }

// Capabilities is what the deployment offers the caller now; discovery uses the caller's access token from ctx.
func (m *Module) Capabilities(ctx context.Context) Capabilities {
	if m.resolver == nil {
		return Capabilities{Languages: []string{}, Voices: []string{}}
	}
	return m.resolver.resolve(ctx).Capabilities
}

func (m *Module) Register(_ context.Context, d app.Deps, r *app.Registry) error {
	if d.Mode != "api" {
		return nil
	}
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	p := newProxy(cfg, auth.AccessToken)
	m.resolver = p.resolver
	r.Route("GET /api/voice/capabilities", auth.Require(http.HandlerFunc(p.capabilities)), true)
	r.Route("POST /api/voice/transcriptions", auth.Require(http.HandlerFunc(p.transcribe)), true)
	r.Route("POST /api/voice/speech", auth.Require(http.HandlerFunc(p.speak)), true)
	return nil
}

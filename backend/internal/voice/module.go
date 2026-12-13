package voice

import (
	"context"
	"net/http"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
)

type Module struct {
	capabilities Capabilities
}

func (*Module) Name() string { return "voice" }

func (m *Module) Capabilities() Capabilities { return m.capabilities }

func (m *Module) Register(_ context.Context, d app.Deps, r *app.Registry) error {
	if d.Mode != "api" {
		return nil
	}
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	m.capabilities = cfg.Capabilities
	p := newProxy(cfg, auth.AccessToken)
	r.Route("GET /api/voice/capabilities", auth.Require(http.HandlerFunc(p.capabilities)), true)
	r.Route("POST /api/voice/transcriptions", auth.Require(http.HandlerFunc(p.transcribe)), true)
	r.Route("POST /api/voice/speech", auth.Require(http.HandlerFunc(p.speak)), true)
	return nil
}

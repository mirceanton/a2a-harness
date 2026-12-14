package attachments

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
)

type Module struct {
	*Service
}

func NewModule() *Module { return &Module{} }

func (*Module) Name() string { return "attachments" }

func (m *Module) Register(_ context.Context, d app.Deps, r *app.Registry) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	cfg.Queries = d.DB.Queries
	cfg.Logger = d.Logger
	cfg.Identity = func(ctx context.Context) (uuid.UUID, error) {
		user, ok := auth.FromContext(ctx)
		if !ok {
			return uuid.Nil, errors.New("sign in required")
		}
		return uuid.Parse(user.ID)
	}
	m.Service = New(cfg)
	if d.Mode != "api" {
		return nil
	}
	r.AttachmentsAvailable = cfg.Store != nil
	mux := http.NewServeMux()
	m.RegisterHTTP(mux)
	r.Route("/api/attachments", mux, true)
	r.Route("/api/attachments/", mux, true)
	return nil
}

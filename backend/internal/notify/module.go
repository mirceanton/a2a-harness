package notify

import (
	"context"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
)

type Module struct{}

func (Module) Name() string                                            { return "notify" }
func (Module) Register(context.Context, app.Deps, *app.Registry) error { return nil }

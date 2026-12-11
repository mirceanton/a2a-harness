// Package modules is the composition root for feature modules.
// Auth is deliberately first so its middleware is outermost and identity is available to later modules.
package modules

import (
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/branding"
)

// All returns every feature module registered in the application.
func All() []app.Module {
	return []app.Module{
		auth.NewModule(),
		branding.Module{},
		a2a.NewModule(),
		catalog.NewModule(),
	}
}

// Package modules is the composition root for feature modules.
// Each feature task appends its module here.
package modules

import (
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/icons"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/branding"
)

// All returns every feature module registered in the application.
func All() []app.Module {
	return []app.Module{
		branding.Module{},
		a2a.NewModule(),
		catalog.NewModule(),
		icons.NewModule(),
	}
}

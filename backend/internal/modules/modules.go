// Package modules is the composition root for feature modules.
// Each feature task appends its module here.
package modules

import (
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/branding"
	"github.com/mirceanton/a2a-harness/backend/internal/chats"
)

// All returns every feature module registered in the application.
func All() []app.Module {
	a2aModule, catalogModule := a2a.NewModule(), catalog.NewModule()
	return []app.Module{
		branding.Module{},
		a2aModule,
		catalogModule,
		chats.NewModule(a2aModule, catalogModule),
	}
}

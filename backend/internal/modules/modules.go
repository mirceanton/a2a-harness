package modules

import (
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
)

// All is the composition root. Each feature task appends its module here.
func All() []app.Module { return []app.Module{a2a.NewModule(), catalog.NewModule()} }

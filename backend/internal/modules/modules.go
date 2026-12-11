package modules

import (
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
)

// All is the composition root. Each feature task appends its module here.
func All() []app.Module { return []app.Module{auth.NewModule()} }

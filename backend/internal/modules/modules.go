// Package modules is the composition root for feature modules.
// Auth is deliberately first so its middleware is outermost and identity is available to later modules.
package modules

import (
	"connectrpc.com/connect"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/icons"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/branding"
	"github.com/mirceanton/a2a-harness/backend/internal/worker/workermodule"
)

// All returns every feature module registered in the application.
// The worker module is last so other modules can register their
// job workers and periodic jobs on Deps.Jobs before the River
// client is built.
func All() []app.Module {
	userTokens := auth.NewUserTokenProvider()
	return []app.Module{
		auth.NewModule(userTokens),
		branding.Module{},
		a2a.NewModule(a2a.WithUserTokens(userTokens)),
		catalog.NewModule(
			catalog.WithTokenSource(auth.AccessToken),
			catalog.WithHandlerOptions(connect.WithInterceptors(auth.Interceptor())),
		),
		icons.NewModule(icons.WithTokenSource(auth.AccessToken), icons.WithMiddleware(auth.Require)),
		workermodule.Module{},
	}
}

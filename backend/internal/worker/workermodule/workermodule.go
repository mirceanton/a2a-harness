// Package workermodule bridges the worker package with the app module system.
// It registers the worker Runner and readiness check on app.Registry,
// keeping the worker package itself free of any import cycle with app.
package workermodule

import (
	"context"
	"fmt"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
)

// Module is the worker feature module, registered in modules.All().
// It must be listed LAST so other modules can register their workers
// and periodic jobs on d.Jobs before the River client is built.
type Module struct{}

func (Module) Name() string { return "worker" }

func (Module) Register(ctx context.Context, d app.Deps, r *app.Registry) error {
	if d.Jobs == nil {
		return fmt.Errorf("worker: Deps.Jobs is nil — ensure it is initialised in main.go")
	}
	// Readiness check for worker mode verifies River started.
	r.Readiness(func(ctx context.Context) error {
		if d.Mode == "worker" && d.Jobs.Client() == nil {
			return fmt.Errorf("river client not started")
		}
		return nil
	})
	if d.Mode == "worker" {
		r.Worker(func(ctx context.Context) error {
			return d.Jobs.Start(ctx)
		})
	}
	return nil
}

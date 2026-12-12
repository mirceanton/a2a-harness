package inject

import (
	"context"
	"log/slog"
	"time"

	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
)

// crossCheck compares the catalog with the gateway's credential modes at startup and warns about every
// mismatch. The cluster may not answer yet, so it retries a few times; a failure to read is not fatal (the
// hook works without the check).
func crossCheck(ctx context.Context, log *slog.Logger, cat *credentials.Catalog, modes Modes) {
	CheckModes(ctx, log, cat, modes, 5, 15*time.Second)
}

// CheckModes runs the cross-check up to attempts times, wait apart, until the modes can be read. It returns
// the problems found (also logged as warnings).
func CheckModes(ctx context.Context, log *slog.Logger, cat *credentials.Catalog, modes Modes, attempts int, wait time.Duration) []string {
	for i := 0; i < attempts; i++ {
		m, err := modes(ctx)
		if err == nil {
			problems := cat.CrossCheck(m)
			for _, p := range problems {
				log.Warn("connected apps: catalog and gateway config disagree", "problem", p)
			}
			if len(problems) == 0 {
				log.Info("connected apps: catalog matches the gateway's user-mode MCP servers")
			}
			return problems
		}
		log.Debug("connected apps: gateway credential modes unavailable", "error", err, "attempt", i+1)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
	log.Warn("connected apps: could not read the gateway config to cross-check the catalog")
	return nil
}

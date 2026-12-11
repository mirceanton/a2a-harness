package branding

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
)

// Module is the branding feature module, registered in app.Modules().
type Module struct{}

func (Module) Name() string { return "branding" }

func (Module) Register(ctx context.Context, d app.Deps, r *app.Registry) error {
	if d.Mode != "api" {
		return nil // branding is api-only, no worker concerns
	}
	handler := NewHandler("", d.Logger) // dir read from HARNESS_BRANDING_DIR env
	// Register as a route so the branding handler lives at /api/branding/.
	// Middleware is applied automatically because the pattern contains /api/
	// (see server.go:81); no auth middleware is registered yet (T05), so
	// these endpoints are currently public as intended.
	r.Route("/api/branding/", handler, false)
	return nil
}

// hashBytes returns a hex-encoded SHA-256 of data.
func hashBytes(data []byte) string {
	h := sha256.Sum256(data)
	return fmt.Sprintf("%x", h[:])
}

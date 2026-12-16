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
	// Fail fast on a malformed image origin allowlist instead of serving a broken /api/config.
	if _, err := imageOrigins(); err != nil {
		return err
	}
	handler := newHandler("", d.Logger) // dir read from HARNESS_BRANDING_DIR env
	handler.attachmentsAvailable = func() bool { return r.AttachmentsAvailable }
	r.Route("/api/config", handler, false)
	r.Route("/api/branding/", handler, false)
	return nil
}

// hashBytes returns a hex-encoded SHA-256 of data.
func hashBytes(data []byte) string {
	h := sha256.Sum256(data)
	return fmt.Sprintf("%x", h[:])
}

package renders

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/attachments"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
)

// Module serves POST /api/renders on the API listener. It reuses the attachments module's S3 store
// (same bucket and presign machinery) and verifies the caller's Keycloak service-account token itself,
// with the gateway client's audience — the same tokens the MCP endpoint accepts. Without the
// attachments store the route still exists and answers 503, as attachment uploads do.
type Module struct {
	Attachments *attachments.Module
}

func (*Module) Name() string { return "renders" }

func (m *Module) Register(ctx context.Context, d app.Deps, r *app.Registry) error {
	if d.Mode != "api" {
		return nil
	}
	var store attachments.Store
	ttl := 15 * time.Minute
	if m.Attachments != nil && m.Attachments.Service != nil {
		store = m.Attachments.ObjectStore()
		ttl = m.Attachments.PresignTTL()
	}
	settings, err := auth.LoadSettings()
	if err != nil {
		return fmt.Errorf("renders: %w", err)
	}
	provider, err := oidc.NewProvider(ctx, settings.Issuer)
	if err != nil {
		return fmt.Errorf("renders: discover OIDC provider: %w", err)
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: settings.GatewayClient})
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	h := &handler{
		verifier: verifier, store: store, presignTTL: ttl, maxBytes: MaxRenderBytes,
		logger: logger, limits: newIdentityLimiter(rateEvery, rateBurst),
	}
	// Agent sandboxes send no Origin header; the bearer token and realm role authenticate the upload.
	if err := auth.ExemptCSRFRoute(http.MethodPost, "/api/renders"); err != nil {
		return err
	}
	r.Route("POST /api/renders", h, true)
	return nil
}

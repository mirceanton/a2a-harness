package renders

import (
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/attachments"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
)

// oidcEnv points auth.LoadSettings at the fake issuer; the renders module reuses those settings.
func oidcEnv(t *testing.T, issuer *fakeIssuer) {
	t.Helper()
	t.Setenv("HARNESS_SESSION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("HARNESS_OIDC_ISSUER", issuer.server.URL)
	t.Setenv("HARNESS_OIDC_CLIENT_ID", "harness")
	t.Setenv("HARNESS_OIDC_CLIENT_SECRET", "test-secret")
	t.Setenv("HARNESS_OIDC_REDIRECT_URL", "https://harness.example/api/auth/callback")
}

func TestModuleRegistersRoute(t *testing.T) {
	issuer := newFakeIssuer(t)
	oidcEnv(t, issuer)
	store := make(fakeStore)
	deps := app.Deps{Mode: "api", DB: &database.Database{}, Logger: slog.New(slog.DiscardHandler)}
	reg := app.NewRegistry(deps)
	// The real CSRF middleware, so the machine-to-machine exemption is exercised.
	csrf, err := auth.CSRF("https://harness.example")
	if err != nil {
		t.Fatal(err)
	}
	reg.Middleware(csrf)
	attachmentModule := &attachments.Module{Service: attachments.New(attachments.Config{Store: store})}
	if err := reg.Register(t.Context(), deps, []app.Module{&Module{Attachments: attachmentModule}}); err != nil {
		t.Fatal(err)
	}
	handler := reg.Handler("api")
	token := issuer.token(t, agentClaims("service-account-kagent-test", UploadRole))

	// An agent sandbox sends no Origin header; the CSRF exemption must let the upload through.
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, imageUpload(t, token, pngBytes))
	if w.Code != http.StatusCreated {
		t.Fatalf("upload through the API handler: %d %s", w.Code, w.Body.String())
	}
	if len(store) != 1 {
		t.Fatalf("store = %v", store)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, imageUpload(t, "", pngBytes))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous upload: %d, want 401", w.Code)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/renders", nil))
	// Only POST is registered; other methods fall through to the /api/ Connect catch-all.
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET: %d, want 404", w.Code)
	}
}

func TestModuleWithoutAttachments(t *testing.T) {
	issuer := newFakeIssuer(t)
	oidcEnv(t, issuer)
	deps := app.Deps{Mode: "api", DB: &database.Database{}, Logger: slog.New(slog.DiscardHandler)}
	reg := app.NewRegistry(deps)
	if err := reg.Register(t.Context(), deps, []app.Module{&Module{}}); err != nil {
		t.Fatal(err)
	}
	handler := reg.Handler("api")
	token := issuer.token(t, agentClaims("service-account-kagent-test", UploadRole))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, imageUpload(t, token, pngBytes))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("upload without a store: %d, want 503", w.Code)
	}
}

func TestModuleWorkerModeIsNoop(t *testing.T) {
	deps := app.Deps{Mode: "worker", DB: &database.Database{}, Logger: slog.New(slog.DiscardHandler)}
	reg := app.NewRegistry(deps)
	if err := (&Module{}).Register(t.Context(), deps, reg); err != nil {
		t.Fatalf("worker mode must not need OIDC settings: %v", err)
	}
}

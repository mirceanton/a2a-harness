package automations

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

// The webhook is called by machines (Alertmanager) that send no Origin, through the real registry handler with
// the CSRF middleware in front. Only that route is exempt: other state-changing /api/ routes still need an Origin.
func TestWebhookPassesCSRFThroughTheComposedHandler(t *testing.T) {
	e := newEnv(t)
	jobs := worker.NewRegistry()
	deps := app.Deps{Config: &config.Config{Environment: "development"}, Mode: "api", DB: &database.Database{Pool: e.pool}, Jobs: jobs}
	reg := app.NewRegistry(deps)
	csrf, err := auth.CSRF("https://harness.test")
	if err != nil {
		t.Fatal(err)
	}
	reg.Middleware(csrf)
	reg.Route("POST /api/other/state", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), true)
	m := NewModule(WithAgents(func() Agents { return agents }), WithTokens(e.tokens), WithKeyring(func() (Sealer, error) { return e.sealer, nil }))
	if err := reg.Register(context.Background(), deps, []app.Module{m}); err != nil {
		t.Fatal(err)
	}
	if err := jobs.Build(context.Background(), e.pool, &worker.Config{}); err != nil {
		t.Fatal(err)
	}
	handler := reg.Handler("api")

	owner := e.user("owner")
	a, secret, err := m.svc.Create(context.Background(), owner, webhookAuto("alerts"))
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(alertmanagerBody))
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	url := "/api/automations/" + a.Id + "/webhook"
	if w := post(url, "Bearer junk"); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "unauthorized") {
		t.Errorf("bad bearer without Origin: %d %s", w.Code, w.Body)
	}
	if w := post(url, "Bearer "+secret); w.Code != http.StatusAccepted {
		t.Errorf("valid bearer without Origin: %d %s", w.Code, w.Body)
	}
	if w := post("/api/other/state", ""); w.Code != http.StatusForbidden {
		t.Errorf("other state-changing route without Origin: %d", w.Code)
	}
	if w := post("/api/automations/"+a.Id+"/other", ""); w.Code != http.StatusForbidden {
		t.Errorf("sibling route under the webhook's prefix: %d", w.Code)
	}
}

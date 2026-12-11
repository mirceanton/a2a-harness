package a2a

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
)

func deps(d *testDB, env, mode string) app.Deps {
	return app.Deps{Config: &config.Config{Environment: env}, Logger: slog.New(slog.DiscardHandler),
		DB: &database.Database{Pool: d.pool, Queries: d.q}, Mode: mode}
}

func TestModuleRequiresAGatewayInProductionOnly(t *testing.T) {
	d := newTestDB(t)
	t.Setenv("HARNESS_GATEWAY_A2A_URL", "")
	if err := NewModule().Register(context.Background(), deps(d, "production", "api"), app.NewRegistry(deps(d, "production", "api"))); err == nil {
		t.Fatal("production must refuse to start without a gateway URL")
	}
	m := NewModule()
	if err := m.Register(context.Background(), deps(d, "development", "api"), app.NewRegistry(deps(d, "development", "api"))); err != nil || m.Tracker() != nil {
		t.Fatalf("development without a gateway should be skipped: %v %v", err, m.Tracker())
	}
	t.Setenv("HARNESS_GATEWAY_A2A_URL", "not a url")
	if err := NewModule().Register(context.Background(), deps(d, "development", "api"), app.NewRegistry(deps(d, "development", "api"))); err == nil {
		t.Fatal("a malformed gateway URL must be rejected")
	}
	t.Setenv("HARNESS_GATEWAY_A2A_URL", "http://gw")
	t.Setenv("HARNESS_A2A_LEASE", "soon")
	if err := NewModule().Register(context.Background(), deps(d, "development", "api"), app.NewRegistry(deps(d, "development", "api"))); err == nil {
		t.Fatal("a malformed duration must be rejected")
	}
}

func TestModuleServesThePublicPushWebhook(t *testing.T) {
	d := newTestDB(t)
	t.Setenv("HARNESS_GATEWAY_A2A_URL", "http://gw.invalid")
	t.Setenv("HARNESS_A2A_LEASE", "1h") // keep the startup sweeper quiet
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewModule()
	dp := deps(d, "production", "api")
	r := app.NewRegistry(dp)
	if err := m.Register(ctx, dp, r); err != nil {
		t.Fatal(err)
	}
	if m.Tracker() == nil || m.Gateway() == nil {
		t.Fatal("module should expose its tracker and gateway")
	}
	t.Cleanup(m.Tracker().Close)
	h := r.Handler("api")
	call := func(method, path string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(`{}`)))
		return rec.Code
	}
	if code := call(http.MethodPost, "/api/a2a/push/"+strings.Repeat("a", 43)); code != http.StatusNotFound {
		t.Fatalf("unknown token = %d", code)
	}
	if code := call(http.MethodGet, "/api/a2a/push/"+strings.Repeat("a", 43)); code != http.StatusNotFound {
		t.Fatalf("only POST is served, GET = %d", code)
	}
}

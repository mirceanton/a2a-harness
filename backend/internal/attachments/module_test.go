package attachments

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/branding"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestAPIStartsWithAttachmentsDisabled(t *testing.T) {
	pool := newTestDB(t)
	t.Setenv("HARNESS_GATEWAY_A2A_URL", "")
	t.Setenv("HARNESS_AGENT_NAMESPACES", "ai-agents")
	t.Setenv("HARNESS_BRANDING_DIR", t.TempDir())
	for _, tc := range []struct{ name, bucket, endpoint string }{
		{"missing bucket", "", "https://s3.eu-central-003.backblazeb2.com"},
		{"missing endpoint", "attachments-test", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HARNESS_S3_BUCKET", tc.bucket)
			t.Setenv("HARNESS_S3_ENDPOINT", tc.endpoint)
			dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
				map[schema.GroupVersionResource]string{{Group: "api.kagent.dev", Version: "v1alpha3", Resource: "agents"}: "AgentList", {Group: "api.kagent.dev", Version: "v1alpha3", Resource: "remotemcpservers"}: "RemoteMCPServerList", {Group: "api.kagent.dev", Version: "v1alpha3", Resource: "modelconfigs"}: "ModelConfigList"})
			deps := app.Deps{Mode: "api", Config: &config.Config{Environment: "development"},
				Logger: slog.New(slog.DiscardHandler), DB: &database.Database{Pool: pool, Queries: db.New(pool)}}
			module := NewModule()
			reg := app.NewRegistry(deps)
			if err := reg.Register(t.Context(), deps, []app.Module{
				branding.Module{}, catalog.NewModule(catalog.WithDynamicClient(dyn)), module,
			}); err != nil {
				t.Fatal(err)
			}
			module.cfg.Identity = func(context.Context) (uuid.UUID, error) { return uuid.New(), nil }
			handler := reg.Handler("api")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("API readiness: %d", w.Code)
			}
			w = httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/config", nil))
			var cfg branding.AppConfig
			if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
				t.Fatal(err)
			}
			available, present := cfg.Features["attachments"]
			if w.Code != http.StatusOK || !present || available {
				t.Fatalf("runtime config should report attachments disabled: %d, %v", w.Code, cfg.Features)
			}
			w = httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, route, nil))
			if w.Code != http.StatusServiceUnavailable || w.Body.String() != "attachments are unavailable\n" {
				t.Fatalf("disabled upload: %d %s", w.Code, w.Body)
			}
			srv := httptest.NewServer(handler)
			defer srv.Close()
			client := harnessv1connect.NewAgentServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL+"/api", connecthttp.WithReadMaxBytes(0))))
			res, err := client.ListAgents(t.Context(), &harnessv1.ListAgentsRequest{})
			if err != nil || res.GetAttachmentsAvailable() {
				t.Fatalf("catalog should report attachments disabled: %v, %v", res, err)
			}
		})
	}
}

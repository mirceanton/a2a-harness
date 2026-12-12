package icons

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func testDeps(t *testing.T, mode string) app.Deps {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://unused@127.0.0.1:1/unused") // never connected
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return app.Deps{Config: &config.Config{Environment: "production"}, Logger: slog.New(slog.DiscardHandler),
		DB: &database.Database{Pool: pool}, Mode: mode}
}

func agentResource(ns, name string, annotations map[string]any) *unstructured.Unstructured {
	meta := map[string]any{"name": name, "namespace": ns, "generation": int64(1)}
	if annotations != nil {
		meta["annotations"] = annotations
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "api.kagent.dev/v1alpha3", "kind": "Agent", "metadata": meta,
		"spec": map[string]any{"template": map[string]any{"inline": map[string]any{"description": "About " + name}}},
		"status": map[string]any{"observedGeneration": int64(1), "conditions": []any{
			map[string]any{"type": "Ready", "status": "True"},
		}},
	}}
}

func iconFakeClient(objs ...runtime.Object) *dynamicfake.FakeDynamicClient {
	agentsGVR := schema.GroupVersionResource{Group: "api.kagent.dev", Version: "v1alpha3", Resource: "agents"}
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentsGVR: "AgentList", {Group: agentsGVR.Group, Version: agentsGVR.Version, Resource: "remotemcpservers"}: "RemoteMCPServerList", {Group: agentsGVR.Group, Version: agentsGVR.Version, Resource: "modelconfigs"}: "ModelConfigList"}, objs...)
}

// requireAuth is a stand-in for T05's auth middleware.
func requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "sign in required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func TestModuleServesIconsThroughTheRealCatalog(t *testing.T) {
	dyn := iconFakeClient(
		agentResource("ai-agents", "homelab-team", map[string]any{catalog.AnnotationKind: "team"}),
		agentResource("ai-agents", "generic-chat", map[string]any{catalog.AnnotationHidden: "true"}),
	)
	m := NewModule(WithDynamicClient(dyn))
	d := testDeps(t, "api")
	r := app.NewRegistry(d)
	if err := m.Register(context.Background(), d, r); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r.Handler("api"))
	defer srv.Close()

	get := func(path string) *http.Response {
		resp, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		return resp
	}
	if resp := get("/api/agents/homelab-team/icon"); resp.StatusCode != http.StatusOK {
		t.Fatalf("visible agent = %d, want 200", resp.StatusCode)
	}
	if resp := get("/api/agents/generic-chat/icon"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("hidden agent = %d, want 404", resp.StatusCode)
	}
	if resp := get("/api/agents/no-such/icon"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown agent = %d, want 404", resp.StatusCode)
	}
	if resp := get("/api/agents/homelab-team/icon"); resp.Header.Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("content type = %q", resp.Header.Get("Content-Type"))
	}
}

// TestModuleMiddlewareOption proves the pluggable wrapper (the plain-HTTP
// counterpart of the catalog's WithHandlerOptions): T05 can pass its auth
// middleware explicitly.
func TestModuleMiddlewareOption(t *testing.T) {
	m := NewModule(
		WithLookup(stubLookup{entries: map[string]catalog.Entry{"homelab-team": entry("homelab-team")}}),
		WithMiddleware(requireAuth),
	)
	d := testDeps(t, "api")
	r := app.NewRegistry(d)
	if err := m.Register(context.Background(), d, r); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r.Handler("api"))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/api/agents/homelab-team/icon")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed out = %d, want 401", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/agents/homelab-team/icon", nil)
	req.Header.Set("Authorization", "Bearer test")
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("signed in = %d, want 200", resp.StatusCode)
	}
}

// TestModulePicksUpRegistryMiddleware proves the automatic path: the /api/
// route is wrapped by whatever middleware the registry holds, so T05's auth
// applies with no icons-side wiring at all.
func TestModulePicksUpRegistryMiddleware(t *testing.T) {
	m := NewModule(WithLookup(stubLookup{entries: map[string]catalog.Entry{"homelab-team": entry("homelab-team")}}))
	d := testDeps(t, "api")
	r := app.NewRegistry(d)
	r.Middleware(server.Middleware(requireAuth)) // what T05 will register
	if err := m.Register(context.Background(), d, r); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r.Handler("api"))
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/api/agents/homelab-team/icon")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("registry auth middleware must wrap the icon route: %d", resp.StatusCode)
	}
}

func TestModuleAnnotationIconEndToEnd(t *testing.T) {
	is := newIconServer(t, pngHandler, 2*time.Second)
	dyn := iconFakeClient(agentResource("ai-agents", "homelab-team", map[string]any{
		catalog.AnnotationIconURL: is.url("/icon.png"),
	}))
	m := NewModule(WithDynamicClient(dyn))
	m.fetcher = is.f // test resolver/allowlist for the httptest host
	d := testDeps(t, "api")
	r := app.NewRegistry(d)
	if err := m.Register(context.Background(), d, r); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r.Handler("api"))
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/api/agents/homelab-team/icon")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != string(pngBytes) {
		t.Fatalf("annotation icon = %d %.80q", resp.StatusCode, body)
	}
	if !strings.Contains(resp.Header.Get("Cache-Control"), "max-age=3600") {
		t.Fatalf("cache control = %q", resp.Header.Get("Cache-Control"))
	}
}

func TestModuleIsInactiveInWorkerMode(t *testing.T) {
	m := NewModule()
	d := testDeps(t, "worker")
	if err := m.Register(context.Background(), d, nil); err != nil {
		t.Fatalf("worker mode: %v", err)
	}
	if m.Name() != "agent-icons" {
		t.Fatalf("name = %q", m.Name())
	}
}

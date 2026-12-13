package catalog

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestModuleRegistersTheAgentServiceBehindTheSuppliedAuth(t *testing.T) {
	cs, _ := newCardServer(t)
	t.Setenv("HARNESS_GATEWAY_A2A_URL", cs.srv.URL)
	t.Setenv("HARNESS_AGENT_NAMESPACES", "ai-agents, elsewhere")
	pool, err := pgxpool.New(context.Background(), "postgres://unused@127.0.0.1:1/unused") // never connected
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	deps := app.Deps{Config: &config.Config{Environment: "production"}, Logger: slog.New(slog.DiscardHandler),
		DB: &database.Database{Pool: pool}, Mode: "api"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds(), fixtureAgents()...)
	signedIn := false
	m := NewModule(WithDynamicClient(dyn),
		WithTokenSource(func(context.Context) (string, error) {
			if !signedIn {
				return "", context.Canceled
			}
			return "user-token", nil
		}))
	reg := app.NewRegistry(deps)
	if err = m.Register(context.Background(), deps, reg); err != nil {
		t.Fatal(err)
	}
	if m.Catalog() == nil {
		t.Fatal("catalog should be exposed to chats")
	}
	srv := httptest.NewServer(reg.Handler("api"))
	defer srv.Close()
	client := harnessv1connect.NewAgentServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL+"/api", connecthttp.WithReadMaxBytes(0))))

	if _, err = client.ListAgents(context.Background(), &harnessv1.ListAgentsRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("signed out: %v", err)
	}
	signedIn = true
	resp, err := client.ListAgents(context.Background(), &harnessv1.ListAgentsRequest{})
	if err != nil || len(resp.Agents) != 8 { // both namespaces; the hidden agent is excluded
		t.Fatalf("signed in: %v %v", resp, err)
	}
	if _, err = client.ListModels(context.Background(), &harnessv1.ListModelsRequest{}); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("other RPCs stay unimplemented: %v", err)
	}
}

func TestAnonymousListAgentsIsRejectedByAuthInterceptor(t *testing.T) {
	t.Setenv("HARNESS_GATEWAY_A2A_URL", "")
	pool, err := pgxpool.New(context.Background(), "postgres://unused@127.0.0.1:1/unused")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	deps := app.Deps{Config: &config.Config{Environment: "development"}, Logger: slog.New(slog.DiscardHandler),
		DB: &database.Database{Pool: pool}, Mode: "api"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds(), fixtureAgents()...)
	module := NewModule(WithDynamicClient(dyn), WithHandlerOptions(auth.Interceptor()))
	registry := app.NewRegistry(deps)
	if err = module.Register(context.Background(), deps, registry); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(registry.Handler("api"))
	defer server.Close()
	client := harnessv1connect.NewAgentServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, server.URL+"/api", connecthttp.WithReadMaxBytes(0))))
	_, err = client.ListAgents(context.Background(), &harnessv1.ListAgentsRequest{})
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous ListAgents code=%v err=%v", connect.CodeOf(err), err)
	}
}

func TestModuleIsInactiveInWorkerMode(t *testing.T) {
	m := NewModule()
	deps := app.Deps{Config: &config.Config{Environment: "production"}, Mode: "worker"}
	if err := m.Register(context.Background(), deps, nil); err != nil || m.Catalog() != nil {
		t.Fatalf("worker mode: %v %v", err, m.Catalog())
	}
}

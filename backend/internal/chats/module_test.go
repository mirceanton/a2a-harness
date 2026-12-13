package chats

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
)

// The module resolves the tracker and catalog per request, so chats keeps working (and says so) when those modules are disabled.
func TestModuleRegistersChatServiceAndToleratesDisabledAgents(t *testing.T) {
	d := newTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	user := d.user(t, "alice")
	deps := app.Deps{Config: &config.Config{Environment: "development", DatabaseURL: d.dsn}, Logger: slog.New(slog.DiscardHandler),
		DB: &database.Database{Pool: d.pool, Queries: d.q}, Mode: "api"}
	m := NewModule(a2a.NewModule(), catalog.NewModule(), WithIdentity(func(ctx context.Context) (Identity, error) {
		return Identity{UserID: user, Token: func() (string, error) { return "t", nil }}, nil
	}))
	reg := app.NewRegistry(deps)
	if err := m.Register(ctx, deps, reg); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(reg.Handler("api"))
	defer srv.Close()
	client := harnessv1connect.NewChatServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL+"/api", connecthttp.WithReadMaxBytes(0))))

	resp, err := client.CreateChat(ctx, &harnessv1.CreateChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.SendMessage(ctx, &harnessv1.SendMessageRequest{ChatId: resp.Chat.Id, Parts: text("@anyone hi")})
	if code(err) != connect.CodeUnavailable {
		t.Fatalf("agents disabled: %v", err)
	}
	if _, err = client.GetChat(ctx, &harnessv1.GetChatRequest{ChatId: uuid.NewString()}); code(err) != connect.CodeNotFound {
		t.Fatalf("unknown chat: %v", err)
	}

	worker := app.Deps{Config: deps.Config, Mode: "worker"}
	if err := NewModule(a2a.NewModule(), catalog.NewModule()).Register(ctx, worker, nil); err != nil {
		t.Fatalf("worker mode registers nothing: %v", err)
	}
}

package modules

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/chats"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
)

// An anonymous call stops at the real auth interceptor, for unary and streaming RPCs alike.
func TestChatServiceRejectsAnonymousCallsThroughTheRealWiring(t *testing.T) {
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	deps := app.Deps{Config: &config.Config{Environment: "development", DatabaseURL: dsn}, Logger: slog.New(slog.DiscardHandler),
		DB: &database.Database{Pool: pool}, Mode: "api"}
	reg := app.NewRegistry(deps)
	if err = chats.NewModule(a2a.NewModule(), catalog.NewModule(), chatAuth()...).Register(ctx, deps, reg); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(reg.Handler("api"))
	defer srv.Close()
	client := harnessv1connect.NewChatServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL+"/api", connecthttp.WithReadMaxBytes(0))))

	_, err = client.ListChats(ctx, &harnessv1.ListChatsRequest{})
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous ListChats: %v", err)
	}
	stream, err := client.StreamChat(ctx, &harnessv1.StreamChatRequest{ChatId: "00000000-0000-0000-0000-000000000000"})
	if err != nil {
		t.Fatal(err)
	}
	var streamErr error
	for {
		_, err := stream.Receive()
		if err != nil {
			streamErr = err
			break
		}
	}
	if errors.Is(streamErr, io.EOF) {
		streamErr = nil
	}
	if connect.CodeOf(streamErr) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous StreamChat: %v", streamErr)
	}
}

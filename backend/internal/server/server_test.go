package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	pb "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	rpc "github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
)

func TestModesWithPostgres(t *testing.T) {
	url := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL to run PostgreSQL integration test")
	}
	d, err := database.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Pool.Close()
	for _, mode := range []string{"api", "worker"} {
		t.Run(mode, func(t *testing.T) {
			s := httptest.NewServer(New(mode, Options{Ping: d.Pool.Ping}))
			defer s.Close()
			for _, path := range []string{"/healthz", "/readyz"} {
				resp, err := http.Get(s.URL + path)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != 200 {
					t.Fatalf("%s: %d", path, resp.StatusCode)
				}
			}
			if mode != "api" {
				return
			}
			client := rpc.NewChatServiceClient(connect.NewClient(connecthttp.NewTransport(s.Client(), s.URL+"/api", connecthttp.WithReadMaxBytes(0))))
			_, err = client.GetChat(context.Background(), &pb.GetChatRequest{})
			if connect.CodeOf(err) != connect.CodeUnimplemented {
				t.Fatalf("GetChat: %v", err)
			}
			req, err := http.NewRequest("POST", s.URL+"/api"+rpc.ChatServiceStreamChatProcedure, strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Connect-Protocol-Version", "1")
			resp, err := s.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			_, _ = io.Copy(io.Discard, resp.Body)
			if got := resp.Header.Get("X-Accel-Buffering"); got != "no" {
				t.Fatalf("stream header: %q", got)
			}
		})
	}
}

func TestMiddlewareScopeAndHealthLogging(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	calls := 0
	middleware := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; next.ServeHTTP(w, r) })
	}
	handler := New("api", Options{Ping: func(context.Context) error { return nil }, Logger: logger, Middleware: []Middleware{middleware}, Routes: []Route{{Pattern: "/public", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })}, {Pattern: "/private", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), UseMiddleware: true}, {Pattern: "GET /api/custom", Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })}}})
	for _, path := range []string{"/healthz", "/readyz"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	if calls != 0 || logs.Len() != 0 {
		t.Fatalf("health passed middleware or logged: %d %q", calls, logs.String())
	}
	for _, path := range []string{"/public", "/private", "/api/custom", "/api/harness.v1.ChatService/GetChat"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	if calls != 3 {
		t.Fatalf("middleware calls = %d, want 3", calls)
	}
}

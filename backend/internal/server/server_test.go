package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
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
			client := rpc.NewChatServiceClient(s.Client(), s.URL+"/api")
			_, err = client.GetChat(context.Background(), connect.NewRequest(&pb.GetChatRequest{}))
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

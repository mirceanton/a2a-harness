package app

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/mirceanton/a2a-harness/backend/internal/server"
)

type testModule struct {
	name     string
	register func(*Registry) error
}

func (m testModule) Name() string                                          { return m.name }
func (m testModule) Register(_ context.Context, _ Deps, r *Registry) error { return m.register(r) }
func TestRegistry(t *testing.T) {
	r := &Registry{options: server.Options{Services: make(map[string]http.Handler)}}
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	modules := []Module{testModule{"one", func(r *Registry) error { return r.Service("/harness.v1.ChatService/", h) }}, testModule{"two", func(r *Registry) error { return r.Service("/harness.v1.ChatService/", h) }}}
	if err := r.Register(context.Background(), Deps{}, modules); err == nil {
		t.Fatal("duplicate service accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	stopped := make(chan struct{})
	r.Worker(func(ctx context.Context) error { close(started); <-ctx.Done(); close(stopped); return ctx.Err() })
	done := make(chan error, 1)
	go func() { done <- r.RunWorkers(ctx) }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("worker: %v", err)
	}
	<-stopped
}

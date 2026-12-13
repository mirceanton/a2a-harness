package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/otelconnect"
	v1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

type Check func(context.Context) error
type Middleware func(http.Handler) http.Handler
type Route struct {
	Pattern       string
	Handler       http.Handler
	UseMiddleware bool
}

// Options supplies replacement service handlers, routes, middleware and readiness checks.
// Register services at their generated path (without /api); RegisterRoutes uses full paths.
type Options struct {
	Ping           Check
	Checks         []Check
	Services       map[string]http.Handler
	RegisterRoutes func(*http.ServeMux)
	Routes         []Route
	Middleware     []Middleware
	Logger         *slog.Logger
}

func New(mode string, o Options) http.Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		checks := append([]Check{o.Ping}, o.Checks...)
		for _, check := range checks {
			if check == nil || check(r.Context()) != nil {
				http.Error(w, "not ready", http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
	})
	if mode == "api" {
		interceptor, _ := otelconnect.NewInterceptor()
		opts := []connect.HandlerOption{connect.WithInterceptors(interceptor)}
		rpc := http.NewServeMux()
		register := func(path string, h http.Handler) {
			if replacement, ok := o.Services[path]; ok {
				h = replacement
			}
			rpc.Handle(path, h)
		}
		register(v1.NewAgentServiceHandler(v1.UnimplementedAgentServiceHandler{}, opts...))
		register(v1.NewAutomationServiceHandler(v1.UnimplementedAutomationServiceHandler{}, opts...))
		register(v1.NewChatServiceHandler(v1.UnimplementedChatServiceHandler{}, opts...))
		register(v1.NewConfigServiceHandler(v1.UnimplementedConfigServiceHandler{}, opts...))
		register(v1.NewConnectedAppServiceHandler(v1.UnimplementedConnectedAppServiceHandler{}, opts...))
		register(v1.NewInboxServiceHandler(v1.UnimplementedInboxServiceHandler{}, opts...))
		register(v1.NewProfileServiceHandler(v1.UnimplementedProfileServiceHandler{}, opts...))
		register(v1.NewShareServiceHandler(v1.UnimplementedShareServiceHandler{}, opts...))
		mux.Handle("/api/", wrap(http.StripPrefix("/api", rpc), o.Middleware))
	}
	for _, route := range o.Routes {
		h := route.Handler
		pattern := route.Pattern
		if i := strings.LastIndexByte(pattern, ' '); i >= 0 {
			pattern = pattern[i+1:]
		}
		if route.UseMiddleware || strings.Contains(pattern, "/api/") {
			h = wrap(h, o.Middleware)
		}
		mux.Handle(route.Pattern, h)
	}
	if o.RegisterRoutes != nil {
		o.RegisterRoutes(mux)
	}
	var h http.Handler = mux
	h = otelhttp.NewHandler(h, "http.request")
	h = instrument(h, o.Logger)
	return h
}
func wrap(h http.Handler, middleware []Middleware) http.Handler {
	for i := len(middleware) - 1; i >= 0; i-- {
		h = middleware[i](h)
	}
	return h
}

// DisableBuffering marks streaming RPC or SSE handlers before they write headers.
func DisableBuffering(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Accel-Buffering", "no")
		h.ServeHTTP(w, r)
	})
}
func instrument(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := make([]byte, 16)
		_, _ = rand.Read(id)
		requestID := hex.EncodeToString(id)
		w.Header().Set("X-Request-ID", requestID)
		// All RPCs can safely disable buffering, including errors from unimplemented streams.
		if len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" {
			w.Header().Set("X-Accel-Buffering", "no")
		}
		defer func() {
			if recoverValue := recover(); recoverValue != nil {
				if recoverValue == http.ErrAbortHandler {
					panic(recoverValue)
				}
				logger.Error("request panic", "request_id", requestID, "stack", string(debug.Stack()))
				http.Error(w, "internal server error", 500)
			}
			if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" {
				logger.Info("request", "request_id", requestID, "method", r.Method, "path", r.URL.Path, "duration", time.Since(start))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

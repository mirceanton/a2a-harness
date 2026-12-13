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

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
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
		var interceptors []connect.ServerInterceptor
		if interceptor, err := otelconnect.NewServerInterceptor(); err != nil {
			o.Logger.Warn("otel connect interceptor unavailable", "error", err)
		} else {
			interceptors = append(interceptors, interceptor)
		}
		rpc := http.NewServeMux()
		server := connect.NewServer(interceptors...)
		mount := false
		register := func(path string, register func(*connect.Server)) {
			if replacement, ok := o.Services[path]; ok {
				rpc.Handle(path, replacement)
				return
			}
			register(server)
			mount = true
		}
		register("/"+v1.AgentServiceName+"/", func(s *connect.Server) {
			v1.RegisterAgentServiceHandler(s, v1.UnimplementedAgentServiceHandler{})
		})
		register("/"+v1.AutomationServiceName+"/", func(s *connect.Server) {
			v1.RegisterAutomationServiceHandler(s, v1.UnimplementedAutomationServiceHandler{})
		})
		register("/"+v1.ChatServiceName+"/", func(s *connect.Server) {
			v1.RegisterChatServiceHandler(s, v1.UnimplementedChatServiceHandler{})
		})
		register("/"+v1.ConfigServiceName+"/", func(s *connect.Server) {
			v1.RegisterConfigServiceHandler(s, v1.UnimplementedConfigServiceHandler{})
		})
		register("/"+v1.ConnectedAppServiceName+"/", func(s *connect.Server) {
			v1.RegisterConnectedAppServiceHandler(s, v1.UnimplementedConnectedAppServiceHandler{})
		})
		register("/"+v1.InboxServiceName+"/", func(s *connect.Server) {
			v1.RegisterInboxServiceHandler(s, v1.UnimplementedInboxServiceHandler{})
		})
		register("/"+v1.ProfileServiceName+"/", func(s *connect.Server) {
			v1.RegisterProfileServiceHandler(s, v1.UnimplementedProfileServiceHandler{})
		})
		register("/"+v1.ShareServiceName+"/", func(s *connect.Server) {
			v1.RegisterShareServiceHandler(s, v1.UnimplementedShareServiceHandler{})
		})
		if mount {
			connecthttp.Mount(rpc, server, connecthttp.WithReadMaxBytes(0))
		}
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

// ServiceHandler mounts the services registered by register on a new server and
// returns it as an http.Handler. Read limits stay unbounded, matching the v1
// handlers' behaviour.
func ServiceHandler(interceptors []connect.ServerInterceptor, register func(*connect.Server)) http.Handler {
	server := connect.NewServer(interceptors...)
	register(server)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(0))
	return mux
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

package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"connectrpc.com/connect"
)

// Interceptor enforces an authenticated identity for Connect unary and
// streaming-handler RPCs. The session middleware itself remains anonymous-safe.
func Interceptor() connect.Interceptor {
	return authInterceptor{}
}

type authInterceptor struct{}

func (authInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if _, ok := FromContext(ctx); !ok {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
		}
		return next(ctx, req)
	}
}
func (authInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}
func (authInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		if _, ok := FromContext(ctx); !ok {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
		}
		return next(ctx, conn)
	}
}

// Require enforces authentication for a plain HTTP handler.
func Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := FromContext(r.Context()); !ok {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var csrfExemptions = struct {
	sync.RWMutex
	prefixes []string
}{prefixes: []string{"/api/a2a/push/", "/api/webhooks/"}}

// ExemptCSRF registers a machine-to-machine API prefix exempt from browser
// CSRF checks. Prefixes must be rooted under /api/.
func ExemptCSRF(prefix string) error {
	if !strings.HasPrefix(prefix, "/api/") || strings.ContainsAny(prefix, "?#") {
		return errors.New("CSRF exemption must be an /api/ path prefix")
	}
	csrfExemptions.Lock()
	defer csrfExemptions.Unlock()
	for _, current := range csrfExemptions.prefixes {
		if current == prefix {
			return nil
		}
	}
	csrfExemptions.prefixes = append(csrfExemptions.prefixes, prefix)
	return nil
}

func csrfExempt(path string) bool {
	csrfExemptions.RLock()
	defer csrfExemptions.RUnlock()
	for _, prefix := range csrfExemptions.prefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// CSRF returns middleware that protects state-changing /api/ requests. An
// existing Fetch Metadata header is authoritative; legacy clients must send a
// matching Origin.
func CSRF(publicOrigin string) (func(http.Handler) http.Handler, error) {
	if publicOrigin == "" {
		return nil, errors.New("public origin is required for CSRF checks")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/api/") || csrfExempt(r.URL.Path) ||
				r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
				next.ServeHTTP(w, r)
				return
			}
			fetchSite := r.Header.Get("Sec-Fetch-Site")
			if fetchSite != "" {
				if fetchSite != "same-origin" && fetchSite != "none" {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
			} else if r.Header.Get("Origin") != publicOrigin {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}

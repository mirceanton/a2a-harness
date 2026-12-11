# Module composition

Append one module to `All()` in `backend/internal/modules/modules.go`. Registration happens before the server starts, in list order. Middleware wraps API RPCs and all `/api/` routes, first registered outermost (register auth before middleware that relies on identity). Health endpoints never pass through it. Routes outside `/api/` opt in with `Route`'s boolean. Readiness checks run after the database ping. Register a `Worker` only in worker mode; it must block until its context is cancelled, then finish cleanup and return. A worker error cancels its peers and shuts down the server. `Deps.Mode` lets a module select its mode. `config.String("OIDC_ISSUER")` reads `HARNESS_OIDC_ISSUER` or `HARNESS_OIDC_ISSUER_FILE`, leaving validation and module-specific settings to the module.

```go
type feature struct{}
func (feature) Name() string { return "feature" }
func (feature) Register(ctx context.Context, d app.Deps, r *app.Registry) error {
    path, h := generated.NewFeatureServiceHandler(myHandler{db: d.DB.Queries})
    if err := r.Service(path, h); err != nil { return err }
    r.Route("/api/feature", http.HandlerFunc(myEndpoint), false)
    r.Readiness(myCheck)
    if d.Mode == "worker" { r.Worker(myWorker) }
    return nil
}
```

Generated Connect handlers supplied by modules should include an `otelconnect` interceptor. `server.DisableBuffering` wraps SSE routes; RPC responses already disable proxy buffering.

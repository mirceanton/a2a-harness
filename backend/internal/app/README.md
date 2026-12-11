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

## Job workers and periodic jobs

Modules register job workers and periodic jobs via `d.Jobs` (type `*worker.Registry`), without type assertions:

```go
func (f feature) Register(ctx context.Context, d app.Deps, r *app.Registry) error {
    // Register a typed job worker:
    river.AddWorker(d.Jobs.Workers(), &MyWorker{db: d.DB.Queries})

    // Register a periodic job:
    d.Jobs.RegisterPeriodic(river.NewPeriodicJob(
        worker.MustCronSchedule("0 */6 * * *"),
        func() (river.JobArgs, *river.InsertOpts) {
            return MyArgs{ID: uuid.New().String()}, nil
        },
        &river.PeriodicJobOpts{RunOnStart: false},
    ))

    // Enqueue a job (from anywhere, including inside a transaction):
    _, err := d.Jobs.Insert(ctx, MyArgs{...}, nil)
    _, err := d.Jobs.InsertTx(ctx, tx, MyArgs{...}, nil)
    return nil
}
```

The worker module (`workermodule.Module`) must be listed last in `modules.All()` so the River client is built from all registrations. `d.Jobs` is nil-safe: if `Build` was never called (e.g. main.go skips it), `Insert`/`InsertTx` return an error.

Generated Connect handlers supplied by modules should include an `otelconnect` interceptor. `server.DisableBuffering` wraps SSE routes; RPC responses already disable proxy buffering.

## Auth

The auth module's session middleware attaches identity but intentionally permits anonymous traffic. Every module registering a protected Connect handler must include `auth.Interceptor()` in its `connect.WithInterceptors(...)` handler options; it rejects anonymous unary and server-streaming calls with `Unauthenticated`. Use `auth.Require(handler)` for protected plain HTTP routes. Keep public routes (including T06 `/api/config` and `/api/branding/*`) unwrapped by `auth.Require`.

State-changing browser requests under `/api/` are checked by the auth module's CSRF middleware. It trusts `Sec-Fetch-Site: same-origin|none`; clients without that header must send an `Origin` matching the origin from `OIDC_REDIRECT_URL`. Machine-to-machine endpoints can register an exact `/api/.../` prefix with `auth.ExemptCSRF`; defaults are `/api/a2a/push/` and `/api/webhooks/`. Do not add browser routes to that list.

T33/T34 should extend the existing `auth` package's `profileHandler` (currently only `GetProfile` is implemented) for additional `ProfileService` methods. Do not register a second `ProfileService`; it is registered once with `auth.Interceptor()`.

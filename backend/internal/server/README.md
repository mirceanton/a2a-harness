# Backend core integration

The `harness api` and `harness worker` modes read optional YAML via `--config FILE` or `HARNESS_CONFIG`. YAML keys are `database_url`, `api_address`, `worker_address`, `environment` and `auto_migrate`. Corresponding `HARNESS_` uppercase environment variables override the file; string variables also support `HARNESS_<NAME>_FILE` (file takes precedence and trailing newlines are removed). Database URL is required. Addresses default to `:8080` and `:8081`; environment defaults to `production` (JSON logs), or `development` (text logs). API auto-migrates by default; worker does not. Override either with `HARNESS_AUTO_MIGRATE=true|false`. Operators can run `harness migrate [--config FILE] up|down|status`; down rolls back one migration. A PostgreSQL advisory lock serializes migrations across replicas.

Modules register RPCs, routes, middleware, readiness checks and workers through the composition layer documented in `../app/README.md`. The server has no write timeout; handlers must manage their own deadlines.

Tracing exports OTLP/HTTP when `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` is set; standard OTEL HTTP exporter settings apply. W3C trace context and baggage propagate even without an exporter.

# Contributing

## Prerequisites

Install Go 1.27, Node.js 24 or newer, npm, Python 3.12 or newer, uv and Make. This repository uses npm (commit `frontend/package-lock.json`); pnpm and Task were not available when scaffolded. From the repository root:

```sh
npm ci --prefix frontend
make lint
make test
make build
make generate
make check-generated
```

Individual targets are `backend-{lint,test,build}`, `frontend-{lint,test,build}`, `agent-{lint,test,build}`, and `proto-{lint,test,build}` (expand the braces in your shell). uv installs the locked agent dependencies automatically. The agent build produces a wheel and source distribution in `agents/generic/dist/`.

Buf v1.61.0, protoc-gen-go v1.36.11, protoc-gen-connect-go v1.19.1 and golangci-lint v2.16.0 are run through pinned `go run` commands; protoc-gen-es v2.11.0 comes from the npm lockfile. No BSR credentials are needed. Generation cleans `backend/gen/` and `frontend/src/lib/gen/` before writing; do not put handwritten files there. Generated Go and TypeScript are committed: run `make generate` after contract changes and commit the result; `make check-generated` checks for modified or untracked generated files and expects those files to be clean before it runs.

## Container images

Three images are built from this repo:

- **`a2a-harness-frontend`** — static SvelteKit SPA served by nginx (SPA fallback, hashed-asset caching, gzip, health check).
- **`a2a-harness-backend`** — single Go binary exposing `api` (default) and `worker` modes.
- **`a2a-harness-generic-agent`** — Python generic chat agent.

Build all three locally (single-arch) with:

```sh
make images
```

Or one at a time: `make image-frontend`, `make image-backend`, `make image-agent`. Set `IMAGE_TAG` to change the tag (default `dev`).

CI (`.github/workflows/images.yml`) builds all three multi-arch (linux/amd64 + linux/arm64) on PRs, and pushes to `ghcr.io/mirceanton/a2a-harness/` on main and version tags.

### Image details

**Frontend**: `/api` is *not* proxied — in production an HTTPRoute splits `/api` to the backend at the gateway. For local development without a gateway, add a `location /api` that proxies to the backend.

**Backend**: built with `CGO_ENABLED=0` and `-trimpath -ldflags "-s -w"` into `gcr.io/distroless/static-debian12:nonroot`. The same image runs both modes: `CMD ["api"]` by default; override with `["worker"]` for the worker.

**Generic agent**: uses the official uv image for the build stage and `python:3.12-slim` for runtime; dependencies installed with `uv sync --frozen --no-dev`. Bytecode is compiled during the build.

All images run as non-root, carry OCI annotations, and are configured through environment variables and mounted files (compatible with the `bjw-s/app-template` chart).

## Layout

| Folder | Contents |
| --- | --- |
| `proto/` | ConnectRPC service definitions, buf config |
| `backend/` | Go module, `cmd/harness` (eventual api and worker modes), internal packages, migrations and queries |
| `frontend/` | Static SvelteKit SPA |
| `agents/generic/` | Python generic chat agent |
| `backend/clickhouse/` | Planned ClickHouse schema and usage views |
| `examples/agentgateway/` | Reference AgentGateway routes and policies (copy into home-ops) |
| `gitops/` | Go module: agent/team bundle templates (`render`), semantic GitOps checks (`check`), CRD schemas and the reusable validate workflow |
| `.github/workflows/` | CI |

## Rules for every task

- Stay in your area; touch other folders only where the task permits.
- The API contract is shared: T02 owns `proto/`; other tasks may add messages or RPCs alongside their consumers without changing existing fields.
- The database is shared: add a new file under `backend/migrations/`; never edit a merged migration.
- Mock what isn't built yet: frontend tasks can use generated clients with mock data; backend tasks can stub interfaces.
- Done means code, tests, lint passing in CI, and a short PR note for the next task.
- Deployment is out of scope: this repo ships images and reference config; home-ops deploys via `bjw-s-labs/app-template`.
- Spikes (S-tasks) produce `docs/spikes/<id>.md` with answer, evidence and decision, noting which section of `design.md` needs updating if the decision changes the design.

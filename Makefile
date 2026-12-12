.PHONY: lint test build generate check-generated backend-lint backend-test backend-build frontend-lint frontend-test frontend-build frontend-e2e agent-lint agent-test agent-build proto-lint proto-test proto-build proto-breaking db-generate db-migrate-test
.PHONY: image-frontend image-backend image-agent images

BUF = go run github.com/bufbuild/buf/cmd/buf@v1.61.0
GOLANGCI = go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
SQLC = go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0

lint: backend-lint frontend-lint agent-lint proto-lint gitops-lint
test: backend-test frontend-test agent-test proto-test gitops-test
build: backend-build frontend-build agent-build proto-build gitops-build

backend-lint:
	cd backend && $(GOLANGCI) run ./...
backend-test:
	cd backend && go test ./...
backend-build:
	cd backend && go build ./...
frontend-lint:
	cd frontend && npm run lint
frontend-test:
	cd frontend && npm test
frontend-build:
	cd frontend && npm run build
frontend-e2e:
	cd frontend && npx playwright test
agent-lint:
	cd agents/generic && uv run --locked ruff check . && uv run --locked ruff format --check .
agent-test:
	cd agents/generic && uv run --locked pytest --durations=10
agent-build:
	cd agents/generic && uv build --out-dir dist
proto-lint:
	cd proto && $(BUF) lint
proto-test:
	cd proto && $(BUF) build -o /dev/null
proto-build: proto-test
proto-breaking:
	cd proto && $(BUF) breaking --against '../.git#branch=main,subdir=proto'
generate:
	cd proto && $(BUF) generate
db-generate:
	cd backend && $(SQLC) generate -f sqlc.yaml
db-migrate-test:
	cd backend && go test -run TestMigrationsUpDownUp .
check-generated: generate db-generate
	@test -z "$$(git status --porcelain --untracked-files=all -- backend/gen backend/internal/db frontend/src/lib/gen)" || (echo 'Generated code is stale; run make generate and commit the result' && exit 1)

# Container images (single-arch for local development).
IMAGE_TAG ?= dev
image-frontend: frontend-build
	docker build -f frontend/Dockerfile -t a2a-harness-frontend:$(IMAGE_TAG) frontend
image-backend:
	docker build -f backend/Dockerfile -t a2a-harness-backend:$(IMAGE_TAG) backend
image-agent:
	docker build -f agents/generic/Dockerfile -t a2a-harness-generic-agent:$(IMAGE_TAG) agents/generic
images: image-frontend image-backend image-agent

.PHONY: gitops-lint
gitops-lint:
	cd gitops && $(GOLANGCI) run ./...
.PHONY: gitops-test
gitops-test:
	cd gitops && go test ./...
.PHONY: gitops-build
gitops-build:
	cd gitops && go build ./...

# syntax=docker/dockerfile:1
# Stage 1: build the Go binary
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src

ARG TARGETOS
ARG TARGETARCH
ARG VERSION

# The context is the repository root: the backend imports ../gitops (render and check libraries, T28).
# Cache module downloads
COPY backend/go.mod backend/go.sum ./backend/
COPY gitops/go.mod gitops/go.sum ./gitops/
WORKDIR /src/backend
RUN go mod download

COPY backend/ /src/backend/
COPY gitops/ /src/gitops/

# Build with cross-compilation (no emulation).
# CGO_ENABLED=0 for a static binary; -trimpath for reproducible builds;
# -s -w strip debug info and symbol table.
# NOTE for T04: add -ldflags "-X main.version=${VERSION}" once cmd/harness
# has a version variable (T04 currently only prints usage).
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags "-s -w" \
    -o /harness ./cmd/harness

# Stage 2: minimal runtime
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /harness /harness

EXPOSE 8080

ARG IMAGE_SOURCE="https://github.com/mirceanton/a2a-harness"
ARG REVISION
ARG VERSION
LABEL org.opencontainers.image.source=${IMAGE_SOURCE} \
      org.opencontainers.image.revision=${REVISION} \
      org.opencontainers.image.version=${VERSION} \
      org.opencontainers.image.title="a2a-harness backend"

ENTRYPOINT ["/harness"]
CMD ["api"]
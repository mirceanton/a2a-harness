# syntax=docker/dockerfile:1
# Stage 1: install dependencies with uv
FROM ghcr.io/astral-sh/uv:0.7-python3.12-bookworm AS build
WORKDIR /app

# Enable bytecode compilation
ENV UV_COMPILE_BYTECODE=1

# Pin the uv link mode so files always end up in the same place
ENV UV_LINK_MODE=copy

COPY pyproject.toml uv.lock ./
RUN uv sync --frozen --no-dev --no-install-project

COPY . ./
RUN uv sync --frozen --no-dev

# Stage 2: slim runtime
FROM python:3.12-slim-bookworm AS runtime
WORKDIR /app

# Create non-root user
RUN groupadd --system --gid 1000 harness && \
    useradd --system --uid 1000 --gid harness --no-create-home harness

COPY --from=build --chown=harness:harness /app /app

# Ensure PATH includes the venv
ENV PATH="/app/.venv/bin:$PATH"

USER harness

EXPOSE 8080

ARG IMAGE_SOURCE="https://github.com/mirceanton/a2a-harness"
ARG REVISION
ARG VERSION
LABEL org.opencontainers.image.source=${IMAGE_SOURCE} \
      org.opencontainers.image.revision=${REVISION} \
      org.opencontainers.image.version=${VERSION} \
      org.opencontainers.image.title="a2a-harness generic agent"

# T16 will add the real agent logic; for now the __main__.py prints a
# placeholder message and exits cleanly.
CMD ["python", "-m", "harness_generic_agent"]
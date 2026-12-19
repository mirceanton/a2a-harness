# syntax=docker/dockerfile:1
# Stage 1: install dependencies with uv
# Python 3.13: CPython 3.12 mmap/munmaps a 16 KiB frame chunk on almost every module import (~58k extra syscalls per
# start), which gVisor makes expensive; 3.13 does not. Build and runtime must be the same minor version so the
# bytecode below is the one the runtime loads.
FROM ghcr.io/astral-sh/uv:0.9-python3.13-bookworm AS build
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
FROM python:3.13-slim-bookworm AS runtime
WORKDIR /app

# Non-root user with the uid Kagent's own runtime images use. Kagent materializes the revision into /config, and
# keeps the durable session database in /data, so both must be writable.
RUN groupadd --system --gid 65532 harness && \
    useradd --system --uid 65532 --gid harness --no-create-home harness && \
    mkdir /config /data && chown harness:harness /config /data

COPY --from=build --chown=harness:harness /app /app

# The official image ships the standard library without bytecode and the non-root user cannot write it, so every
# start would compile ~200 stdlib modules again. Precompile it (the venv's own bytecode comes from `uv sync` above).
RUN python -m compileall -q -j0 "$(python -c 'import sysconfig; print(sysconfig.get_paths()["stdlib"])')"

# Ensure PATH includes the venv
ENV PATH="/app/.venv/bin:$PATH" \
    PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1

USER 65532:65532

EXPOSE 8080

ARG IMAGE_SOURCE="https://github.com/mirceanton/a2a-harness"
ARG REVISION
ARG VERSION
LABEL org.opencontainers.image.source=${IMAGE_SOURCE} \
      org.opencontainers.image.revision=${REVISION} \
      org.opencontainers.image.version=${VERSION} \
      org.opencontainers.image.title="a2a-harness generic agent"

# A Kagent BYO Harness must set spec.workload.command itself; this is the same command.
# `harness-generic-agent local` runs the agent without Kagent, for development.
CMD ["harness-generic-agent", "serve", "--host", "0.0.0.0", "--port", "8080"]
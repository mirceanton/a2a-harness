"""Builds the A2A application: the Kagent BYO runtime (gRPC + TaskStore) or a local HTTP one for development."""

from __future__ import annotations

import contextlib
import functools
import json
import os
from typing import Any

import uvicorn
from a2a.types import AgentCapabilities, AgentCard, AgentInterface
from fastapi import FastAPI
from google.protobuf.json_format import ParseDict
from kagent.adk import KAgentApp
from kagent.adk import _a2a as kagent_a2a

from .agent import agent_factory
from .exchange import TokenExchanger
from .executor import GenericAgentExecutor
from .settings import Settings
from .startup import BootstrapPrefetch, mark


async def _no_lifespan(_app: FastAPI):
    yield


class GenericKAgentApp(KAgentApp):
    """KAgentApp whose executor is ours. KAgentApp builds its executor inline, so the class it instantiates is
    swapped for the duration of `build`; the kagent-adk version is pinned, see pyproject.toml."""

    def __init__(self, *, settings: Settings, exchanger: TokenExchanger, **kwargs: Any) -> None:
        super().__init__(root_agent_factory=agent_factory(settings), **kwargs)
        self._settings = settings
        self._exchanger = exchanger
        self._local = False

    def _readiness_lifespan(self):
        """KAgentApp hard-codes its /readyz probe listener to port 8081. Substrate needs it; local runs do not, and
        the fixed port would stop two local apps (or a privileged-port-free CI runner) from coexisting."""
        if self._local:
            return contextlib.asynccontextmanager(_no_lifespan)
        readiness = super()._readiness_lifespan()

        @contextlib.asynccontextmanager
        async def lifespan(app: FastAPI):
            mark("opening the readiness listener")
            async with readiness(app):
                mark("readiness listener open")
                yield

        return lifespan

    def build(self, local: bool = False) -> FastAPI:
        self._local = local
        original = kagent_a2a.A2aAgentExecutor
        kagent_a2a.A2aAgentExecutor = functools.partial(
            GenericAgentExecutor, settings=self._settings, exchanger=self._exchanger
        )
        try:
            return super().build(local=local)
        finally:
            kagent_a2a.A2aAgentExecutor = original


def local_card() -> AgentCard:
    return AgentCard(
        name="generic_agent",
        description="Generic chat agent (local development)",
        version="v1",
        supported_interfaces=[
            AgentInterface(url="http://localhost:8080", protocol_binding="JSONRPC", protocol_version="1.0")
        ],
        capabilities=AgentCapabilities(streaming=True),
        default_input_modes=["text"],
        default_output_modes=["text"],
        skills=[],
    )


def build_local_app(settings: Settings, exchanger: TokenExchanger) -> FastAPI:
    """In-memory sessions, JSON-RPC at `/`; no Kagent controller needed."""
    app = GenericKAgentApp(
        settings=settings,
        exchanger=exchanger,
        agent_card=local_card(),
        kagent_api_url="",
        app_name="generic_agent",
        stream=True,
        # Port 0: the private A2A gRPC listener is unused locally; KAgentApp would bind [::]:80 (privileged).
        a2a_grpc_address="127.0.0.1:0",
    )
    return app.build(local=True)


def serve_byo(
    settings: Settings, host: str, port: int, config_dir: str, prefetch: BootstrapPrefetch | None = None
) -> None:
    """Start as a Kagent BYO harness, the way `kagent-adk static` does (the config is compiled by the controller).
    `prefetch` is the revision fetch `__main__` started before the imports; without one it runs here."""
    from kagent.adk.types import parse_config
    from kagent.core import KAgentConfig, bootstrap, configure_logging, instrument_app, materialize_from_bootstrap
    from kagent.core.telemetry import conv

    if prefetch is not None:
        prefetch.wait()
    else:
        materialize_from_bootstrap(config_dir)
    mark("revision ready")
    with open(os.path.join(config_dir, "config.json")) as f:
        config = parse_config(json.load(f))
    runtime = config.runtime
    kagent_config = KAgentConfig(runtime=runtime)
    configure_logging(runtime.log_level or "info")
    with open(os.path.join(config_dir, "agent-card.json")) as f:
        card = ParseDict(json.load(f), AgentCard())

    app = GenericKAgentApp(
        settings=settings,
        exchanger=TokenExchanger(settings),
        agent_card=card,
        kagent_api_url=kagent_config.api_url,
        app_name=kagent_config.app_name,
        stream=True,
        config=config,
    ).build()
    mark("app built")
    bootstrap(conv.KagentRuntimeValues.BYO, fallback_name=card.name, config=runtime)
    instrument_app(app)
    mark("telemetry ready; starting the server")
    uvicorn.run(app, host=host, port=port, log_level=runtime.log_level or "info", log_config=None)

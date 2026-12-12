"""The ADK agent for one turn: model and MCP toolsets built from the turn's config, authenticated as the user."""

from __future__ import annotations

import contextvars
from collections.abc import Callable
from dataclasses import dataclass
from typing import Any

import httpx
import httpx2
from google.adk.agents import BaseAgent, LlmAgent
from google.adk.tools.mcp_tool.mcp_session_manager import StreamableHTTPConnectionParams
from google.adk.tools.mcp_tool.mcp_toolset import McpToolset
from kagent.adk.models._openai import BaseOpenAI
from opentelemetry import context as otel_context
from opentelemetry import trace
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator
from pydantic import ConfigDict, Field

from .request import TurnConfig
from .settings import Settings
from .upstream import ErrorSink, response_hook


@dataclass
class Turn:
    """Everything one request needs. Set in a context variable by the executor; the agent factory reads it."""

    config: TurnConfig
    gateway_token: str  # the exchanged token: sub = user, azp = act.sub = this agent
    sink: ErrorSink
    toolsets: list[McpToolset]  # one per selected MCP server, in order


current_turn: contextvars.ContextVar[Turn | None] = contextvars.ContextVar("generic_agent_turn", default=None)
trace_context = TraceContextTextMapPropagator()


def trace_from_headers(headers: Any) -> otel_context.Context | None:
    """The caller's W3C trace context from the request headers/metadata Kagent hands to the executor.

    Kagent's own instrumentation only extracts it when a trace or metric exporter is enabled, which the worker pools
    switch off; reading the header here keeps usage attribution independent of that. A current valid span (set by
    the instrumentation) wins; baggage is never taken.
    """
    if not isinstance(headers, dict) or trace.get_current_span().get_span_context().is_valid:
        return None
    carrier = {k.lower(): v for k, v in headers.items() if isinstance(k, str) and isinstance(v, str)}
    wanted = {k: carrier[k] for k in ("traceparent", "tracestate") if k in carrier}
    if "traceparent" not in wanted:
        return None
    ctx = trace_context.extract(wanted)
    return ctx if trace.get_current_span(ctx).get_span_context().is_valid else None


async def forward_trace(request: httpx.Request | httpx2.Request) -> None:
    """Keep the incoming Kagent trace on model and MCP requests, without forwarding baggage."""
    carrier: dict[str, str] = {}
    trace_context.inject(carrier)
    request.headers.update(carrier)


class GatewayModel(BaseOpenAI):
    """OpenAI-compatible model on the gateway that records 401/403 answers in the turn's error sink."""

    model_config = ConfigDict(arbitrary_types_allowed=True)
    error_sink: ErrorSink | None = Field(default=None, exclude=True)

    def _create_http_client(self) -> httpx.AsyncClient | None:
        hooks = []
        if self.error_sink is not None:
            hooks.append(response_hook(f"model {self.model}", None, self.error_sink))
        # OpenAI's SDK defaults (long timeout, no redirects) are kept by passing only what differs.
        return httpx.AsyncClient(
            timeout=httpx.Timeout(600.0, connect=5.0), event_hooks={"request": [forward_trace], "response": hooks}
        )


def _mcp_client_factory(server: str, sink: ErrorSink) -> Callable[..., httpx2.AsyncClient]:
    def factory(
        headers: dict[str, str] | None = None, timeout: httpx2.Timeout | None = None, auth: httpx2.Auth | None = None
    ) -> httpx2.AsyncClient:
        return httpx2.AsyncClient(
            headers=headers,
            timeout=timeout or httpx2.Timeout(30.0, read=300.0),
            auth=auth,
            event_hooks={"request": [forward_trace], "response": [response_hook(f"MCP server {server}", server, sink)]},
        )

    return factory


def build_toolset(settings: Settings, gateway_token: str, sink: ErrorSink, server: str) -> McpToolset:
    params = StreamableHTTPConnectionParams(
        url=f"{settings.mcp_base_url}/{server}",
        headers={"Authorization": f"Bearer {gateway_token}"},
        httpx_client_factory=_mcp_client_factory(server, sink),
    )
    return McpToolset(connection_params=params, tool_name_prefix=server)


def build_agent(settings: Settings, turn: Turn) -> LlmAgent:
    model = GatewayModel(
        model=turn.config.model,
        base_url=settings.llm_base_url,
        api_key=turn.gateway_token,
        error_sink=turn.sink,
    )
    system_prompt = turn.config.system_prompt
    return LlmAgent(
        name="generic_agent",
        description="Chats with the selected model and the selected MCP servers, as the calling user.",
        model=model,
        # A callable keeps ADK from treating `{name}` in a user-supplied prompt as a state variable.
        instruction=lambda _context: system_prompt,
        tools=list(turn.toolsets),
    )


def agent_factory(settings: Settings) -> Callable[[], BaseAgent]:
    """The `root_agent_factory` for KAgentApp: called once per request, inside the executor's turn context."""

    def factory() -> BaseAgent:
        turn = current_turn.get()
        if turn is None:
            raise RuntimeError("no turn is active: the executor must set it before the runner is created")
        return build_agent(settings, turn)

    return factory

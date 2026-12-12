"""Local stand-ins for Keycloak and AgentGateway, served over real HTTP so the agent runs its real clients."""

from __future__ import annotations

import asyncio
import base64
import contextlib
import json
import time
from collections.abc import AsyncIterator
from dataclasses import dataclass, field
from typing import Any
from urllib.parse import parse_qs

import uvicorn
from mcp.server.mcpserver import MCPServer
from starlette.applications import Starlette
from starlette.requests import Request
from starlette.responses import JSONResponse, Response, StreamingResponse
from starlette.routing import Route


def make_jwt(claims: dict[str, Any]) -> str:
    def part(value: dict[str, Any]) -> str:
        return base64.urlsafe_b64encode(json.dumps(value).encode()).rstrip(b"=").decode()

    return f"{part({'alg': 'none'})}.{part(claims)}.sig"


def claims_of(token: str) -> dict[str, Any]:
    payload = token.split(".")[1]
    return json.loads(base64.urlsafe_b64decode(payload + "=" * (-len(payload) % 4)))


def bearer(headers: Any) -> str | None:
    value = headers.get("authorization", "")
    return value.removeprefix("Bearer ") if value.startswith("Bearer ") else None


@contextlib.asynccontextmanager
async def serve(app: Any) -> AsyncIterator[str]:
    """Run an ASGI app on a free local port; yields its base URL."""
    server = uvicorn.Server(uvicorn.Config(app, host="127.0.0.1", port=0, log_level="warning", lifespan="on"))
    task = asyncio.create_task(server.serve())
    try:
        async with asyncio.timeout(20):
            while not server.started:
                if task.done():  # startup failed (uvicorn exits the process-style): fail the test, do not hang
                    raise RuntimeError("server failed to start")
                await asyncio.sleep(0.01)
    except BaseException:
        server.should_exit = True
        task.cancel()
        raise
    port = server.servers[0].sockets[0].getsockname()[1]
    try:
        yield f"http://127.0.0.1:{port}"
    finally:
        server.should_exit = True
        with contextlib.suppress(asyncio.CancelledError):
            await task


# --- Keycloak ----------------------------------------------------------------------------------------------------


@dataclass
class FakeKeycloak:
    """Token endpoint implementing just enough of Keycloak's standard token exchange."""

    client_id: str = "harness-generic-agent"
    lifetime: int = 300
    requests: list[dict[str, Any]] = field(default_factory=list)
    fail_with: tuple[int, dict[str, str]] | None = None
    counter: int = 0

    async def token(self, request: Request) -> Response:
        form = {k: v[0] for k, v in parse_qs((await request.body()).decode()).items()}
        self.requests.append({"form": form, "authorization": request.headers.get("authorization")})
        if self.fail_with:
            status, body = self.fail_with
            return JSONResponse(body, status_code=status)
        subject = claims_of(form["subject_token"])
        if "act" in subject:  # what Keycloak's standard exchange does
            return JSONResponse({"error": "invalid_request", "error_description": "delegation claim"}, 400)
        self.counter += 1
        claims = {
            "sub": subject["sub"],
            "azp": self.client_id,
            "aud": form["audience"],
            "act": {"sub": self.client_id},
            "n": self.counter,
        }
        return JSONResponse({"access_token": make_jwt(claims), "expires_in": self.lifetime})

    def app(self) -> Starlette:
        return Starlette(routes=[Route("/token", self.token, methods=["POST"])])


class _Asgi:
    """Starlette treats a callable object (not a function) as a raw ASGI app."""

    def __init__(self, app: Any) -> None:
        self._app = app

    async def __call__(self, scope: Any, receive: Any, send: Any) -> None:
        await self._app(scope, receive, send)


# --- AgentGateway: model route and MCP routes ----------------------------------------------------------------------


@dataclass
class FakeGateway:
    """`/v1/chat/completions` (scripted model) and `/mcp/<server>` (echo, not-connected, expired)."""

    llm_calls: list[dict[str, Any]] = field(default_factory=list)  # {"authorization", "body"}
    mcp_calls: dict[str, list[str | None]] = field(default_factory=dict)  # server -> bearer tokens seen
    tool_to_call: str | None = "echo_echo"  # the model calls this tool once, when it is offered
    llm_status: int = 200
    llm_headers: dict[str, str] = field(default_factory=dict)  # sent with a non-200 model answer
    llm_error_body: Any = field(default_factory=lambda: {"error": "nope"})  # None answers with no body

    def __post_init__(self) -> None:
        self.echo = MCPServer("echo")

        @self.echo.tool()
        def echo(text: str) -> str:
            """Echo the text back."""
            return f"echo: {text}"

        self._echo_app = self.echo.streamable_http_app(streamable_http_path="/")

    async def chat(self, request: Request) -> Response:
        body = await request.json()
        self.llm_calls.append({"authorization": bearer(request.headers), "body": body})
        if self.llm_status != 200:
            if self.llm_error_body is None:
                return Response(status_code=self.llm_status, headers=self.llm_headers)
            return JSONResponse(self.llm_error_body, status_code=self.llm_status, headers=self.llm_headers)
        messages = body["messages"]
        tools = [t["function"]["name"] for t in body.get("tools") or []]
        if messages[-1]["role"] == "tool":
            message: dict[str, Any] = {"role": "assistant", "content": f"tool said: {messages[-1]['content']}"}
        elif self.tool_to_call and self.tool_to_call in tools:
            call = {"id": "call_1", "type": "function"}
            call["function"] = {"name": self.tool_to_call, "arguments": json.dumps({"text": "hi"})}
            message = {"role": "assistant", "content": None, "tool_calls": [call]}
        else:
            message = {"role": "assistant", "content": f"hello from {body['model']}"}
        return self._completion(body, message)

    def _completion(self, body: dict[str, Any], message: dict[str, Any]) -> Response:
        finish = "tool_calls" if message.get("tool_calls") else "stop"
        base = {"id": "chatcmpl-1", "created": int(time.time()), "model": body["model"]}
        if not body.get("stream"):
            choice = {"index": 0, "message": message, "finish_reason": finish}
            return JSONResponse({**base, "object": "chat.completion", "choices": [choice]})

        async def events() -> AsyncIterator[str]:
            delta = dict(message)
            if "tool_calls" in delta:
                delta["tool_calls"] = [{**c, "index": 0} for c in delta["tool_calls"]]
            for choice in (
                {"index": 0, "delta": delta, "finish_reason": None},
                {"index": 0, "delta": {}, "finish_reason": finish},
            ):
                yield f"data: {json.dumps({**base, 'object': 'chat.completion.chunk', 'choices': [choice]})}\n\n"
            yield "data: [DONE]\n\n"

        return StreamingResponse(events(), media_type="text/event-stream")

    def app(self) -> Starlette:
        async def mcp(scope: Any, receive: Any, send: Any) -> None:
            request = Request(scope)
            server = scope["path_params"]["server"]
            self.mcp_calls.setdefault(server, []).append(bearer(request.headers))
            if server == "echo":
                scope = {**scope, "path": "/", "raw_path": b"/", "root_path": ""}
                await self._echo_app(scope, receive, send)
            elif server == "gh":  # user mode, nothing connected (S6)
                body = {"error": "not_connected", "server": "gh", "connect_url": "https://harness.test/connect?gh"}
                await JSONResponse(body, 403, headers={"x-harness-error": "not_connected"})(scope, receive, send)
            else:  # the upstream rejects the injected token
                await JSONResponse({"error": "expired"}, 401)(scope, receive, send)

        @contextlib.asynccontextmanager
        async def lifespan(_app: Starlette) -> AsyncIterator[None]:
            async with self._echo_app.router.lifespan_context(self._echo_app):
                yield

        return Starlette(
            routes=[
                Route("/v1/chat/completions", self.chat, methods=["POST"]),
                Route("/mcp/{server}", endpoint=_Asgi(mcp), methods=["GET", "POST", "DELETE"]),
            ],
            lifespan=lifespan,
        )

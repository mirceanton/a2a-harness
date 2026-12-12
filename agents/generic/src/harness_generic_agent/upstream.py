"""Recognising upstream refusals (gateway, MCP servers) in HTTP responses."""

from __future__ import annotations

import json
import logging
from typing import Any

from .errors import (
    BUDGET_REACHED,
    MODEL_RATE_LIMITED,
    NOT_CONNECTED,
    SESSION_EXPIRED,
    UPSTREAM_FORBIDDEN,
    UPSTREAM_UNAUTHORIZED,
    HarnessError,
)

logger = logging.getLogger(__name__)

# Set by the credential hook on an MCP backend when the user has no stored token for the app (S6).
NOT_CONNECTED_HEADER = "x-harness-error"


class ErrorSink:
    """Collects the structured errors seen while one turn runs. The first one decides how the turn is reported."""

    def __init__(self) -> None:
        self.errors: list[HarnessError] = []
        self.warnings: list[HarnessError] = []  # non-fatal; never decide how the turn is reported, none are merged

    def record(self, error: HarnessError) -> None:
        if not any((e.code, e.server) == (error.code, error.server) for e in self.errors):
            self.errors.append(error)


def classify(label: str, server: str | None, status: int, headers: Any, body: bytes) -> HarnessError | None:
    """Map an upstream HTTP response to a structured error, or None when it is not one we report.

    `label` names what was called for the message; `server` is the MCP server name, or None for the model route.
    """
    if status == 429 and server is None:
        # Both the gateway's rate-limit service (the user's token budget) and the provider answer 429.
        if _is_budget_limit(headers, body):
            return HarnessError(BUDGET_REACHED, "Budget reached")
        return HarnessError(MODEL_RATE_LIMITED, "The model is rate limited right now. Try again in a moment.")
    if status == 401 and server is None:
        # The user's token ran out while the turn was running; sending the message again uses a fresh one.
        return HarnessError(SESSION_EXPIRED, "Your session expired during the turn. Send the message again.")
    if status == 401:
        return HarnessError(UPSTREAM_UNAUTHORIZED, f"{label}: the gateway rejected the user's token", server=server)
    if status != 403:
        return None
    if headers.get(NOT_CONNECTED_HEADER, "").lower() == NOT_CONNECTED:
        detail = _json(body)
        if server is None and isinstance(detail.get("server"), str):
            server = detail["server"]
        connect_url = detail.get("connect_url") if isinstance(detail.get("connect_url"), str) else None
        return HarnessError(
            NOT_CONNECTED,
            f"{server} is not connected: connect it in Connected apps first",
            server=server,
            connect_url=connect_url,
        )
    return HarnessError(UPSTREAM_FORBIDDEN, f"{label}: access is not permitted for this user", server=server)


def _is_budget_limit(headers: Any, body: bytes) -> bool:
    """Decide by the body first. The gateway stamps advisory x-ratelimit-* headers on every response while the limiter
    is deployed (allowed checks and a provider's own 429 included), so they prove nothing alone. A body that names the
    budget is the limiter (the gateway rewrites its denial to {"error":{"code":"budget_reached"}}); any other non-empty
    body is the provider throttling. Only a bare, empty-bodied 429 is judged by the headers, and then only
    x-ratelimit-remaining at zero counts: an advisory header on a throttled request still shows allowance left."""
    text = body[:4096].decode("utf-8", "replace").strip().lower()
    if text:
        return "budget_reached" in text or "token budget" in text or "budget reached" in text
    lowered = {str(name).lower(): value for name, value in headers.items()} if headers else {}
    try:
        return int(str(lowered.get("x-ratelimit-remaining", "")).strip()) <= 0
    except ValueError:
        return False


def _json(body: bytes) -> dict[str, Any]:
    try:
        value = json.loads(body)
    except ValueError:
        return {}
    return value if isinstance(value, dict) else {}


def response_hook(label: str, server: str | None, sink: ErrorSink):
    """Record upstream refusals in `sink`. Works for httpx and httpx2 clients."""

    async def hook(response: Any) -> None:
        if response.status_code not in (401, 403, 429):
            return
        await response.aread()
        error = classify(label, server, response.status_code, response.headers, response.content)
        if error is not None:
            sink.record(error)

    return hook

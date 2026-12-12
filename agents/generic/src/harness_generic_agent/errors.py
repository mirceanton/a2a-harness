"""Structured errors the agent reports to its A2A caller."""

from __future__ import annotations

from typing import Any

# Error codes. They are part of the contract with the backend (T17, T25); see README.md.
INVALID_REQUEST = "invalid_request"  # the message metadata is missing or malformed
MODEL_NOT_ALLOWED = "model_not_allowed"
MCP_SERVER_NOT_ALLOWED = "mcp_server_not_allowed"
UNAUTHENTICATED = "unauthenticated"  # no usable user token reached the agent
DELEGATED_TOKEN_REFUSED = "delegated_token_refused"  # the user token already carries `act`
TOKEN_EXCHANGE_FAILED = "token_exchange_failed"
NOT_CONNECTED = "not_connected"  # the user has not connected the app behind an MCP server
BUDGET_REACHED = "budget_reached"  # the gateway's rate-limit service refused the call (per-user token budget)
MODEL_RATE_LIMITED = "model_rate_limited"  # HTTP 429 without that service's signal: the provider is throttling
SESSION_EXPIRED = "session_expired"  # the gateway rejected the user's token on a model call, mid-turn
UPSTREAM_UNAUTHORIZED = "upstream_unauthorized"  # the gateway or an MCP server answered 401
MCP_UNAVAILABLE = "mcp_unavailable"  # an MCP server could not be reached or initialised
UPSTREAM_FORBIDDEN = "upstream_forbidden"  # the gateway answered 403 (missing role)
# Not fatal: an attachment could not be passed to the model. Reported as a warning in the turn's errors metadata.
ATTACHMENT_UNSUPPORTED = "attachment_unsupported"


class HarnessError(Exception):
    """An error with a stable code. `message` is safe to show to the user (it never carries a token)."""

    def __init__(
        self,
        code: str,
        message: str,
        *,
        server: str | None = None,
        connect_url: str | None = None,
    ) -> None:
        super().__init__(message)
        self.code = code
        self.message = message
        self.server = server
        self.connect_url = connect_url

    def to_dict(self) -> dict[str, Any]:
        data: dict[str, Any] = {"code": self.code, "message": self.message}
        if self.server:
            data["server"] = self.server
        if self.connect_url:
            data["connect_url"] = self.connect_url
        return data

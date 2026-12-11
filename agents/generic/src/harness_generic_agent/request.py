"""The per-turn configuration the caller puts in the A2A message metadata."""

from __future__ import annotations

import re
from dataclasses import dataclass
from typing import Any

from .errors import INVALID_REQUEST, MCP_SERVER_NOT_ALLOWED, MODEL_NOT_ALLOWED, HarnessError
from .settings import Settings

# The one metadata key T17 sets on every user message. Its value is a JSON object, see TurnConfig.parse.
METADATA_KEY = "harness.mirceanton.com/chat-config"

_SERVER_NAME = re.compile(r"^[a-z0-9]([a-z0-9-]*[a-z0-9])?$")
_MAX_SYSTEM_PROMPT = 32_000


@dataclass(frozen=True)
class TurnConfig:
    model: str
    mcp_servers: tuple[str, ...]
    system_prompt: str

    @classmethod
    def parse(cls, metadata: dict[str, Any] | None, settings: Settings) -> TurnConfig:
        """Validate the metadata of one message against the allowlists.

        Shape: ``{METADATA_KEY: {"model": str, "mcpServers": [str], "systemPrompt": str}}``. `model` is required;
        `mcpServers` defaults to none and `systemPrompt` to the deployment default.
        """
        raw = (metadata or {}).get(METADATA_KEY)
        if not isinstance(raw, dict):
            raise HarnessError(INVALID_REQUEST, f"message metadata {METADATA_KEY!r} is missing or not an object")
        unknown = set(raw) - {"model", "mcpServers", "systemPrompt"}
        if unknown:
            raise HarnessError(INVALID_REQUEST, f"unknown fields in {METADATA_KEY!r}: {', '.join(sorted(unknown))}")

        model = raw.get("model")
        if not isinstance(model, str) or not model:
            raise HarnessError(INVALID_REQUEST, "'model' is required and must be a string")
        if model not in settings.allowed_models:
            raise HarnessError(MODEL_NOT_ALLOWED, f"model {model!r} is not allowed")

        servers = raw.get("mcpServers", [])
        if not isinstance(servers, list) or not all(isinstance(s, str) for s in servers):
            raise HarnessError(INVALID_REQUEST, "'mcpServers' must be a list of strings")
        for server in servers:
            if not _SERVER_NAME.match(server) or server not in settings.allowed_mcp_servers:
                raise HarnessError(MCP_SERVER_NOT_ALLOWED, f"MCP server {server!r} is not allowed", server=server)

        prompt = raw.get("systemPrompt", settings.default_system_prompt)
        if not isinstance(prompt, str) or len(prompt) > _MAX_SYSTEM_PROMPT:
            raise HarnessError(
                INVALID_REQUEST, f"'systemPrompt' must be a string of at most {_MAX_SYSTEM_PROMPT} chars"
            )
        return cls(
            model=model,
            mcp_servers=tuple(dict.fromkeys(servers)),
            system_prompt=prompt or settings.default_system_prompt,
        )

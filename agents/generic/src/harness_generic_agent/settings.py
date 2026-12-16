"""Deployment configuration, read from environment variables.

A Kagent Harness only accepts literal environment values, so nothing here is a secret: the Keycloak client
secret is added to token requests by the sandbox's egress gateway (see the operator guide, docs/operations.md).
"""

from __future__ import annotations

import os
from collections.abc import Mapping
from dataclasses import dataclass
from typing import Any

import httpx

# What to send as the client credential on the Keycloak token endpoint.
CLIENT_AUTH_SECRET = "secret"  # client_secret_post, GENERIC_AGENT_CLIENT_SECRET (local runs, tests)
CLIENT_AUTH_EGRESS = "egress"  # a placeholder `Authorization: Basic` header that the egress gateway fills in

# Value the egress gateway replaces; Kagent documents this exact placeholder.
EGRESS_PLACEHOLDER = "kagent-credential-injected"

# The attachment store the harness backend presigns against (T13). URL parts are fetched only from these
# origins; an empty list allows any http(s) origin (local runs).
DEFAULT_ATTACHMENT_ORIGINS = "https://s3.eu-central-003.backblazeb2.com"


def attachment_origin(url: httpx.URL) -> str:
    """The origin of a URL as httpx parses it: lowercase host, explicit port (the scheme's default when absent)."""
    port = url.port or (443 if url.scheme == "https" else 80)
    return f"{url.scheme}://{url.host}:{port}"


def _split(value: str) -> frozenset[str]:
    return frozenset(item.strip() for item in value.split(",") if item.strip())


def _origins(value: str) -> frozenset[str]:
    origins: set[str] = set()
    for item in value.split(","):
        item = item.strip()
        if not item:
            continue
        try:
            url = httpx.URL(item)
        except Exception:
            raise ValueError("GENERIC_AGENT_ATTACHMENT_ORIGINS must list origins like https://s3.example.com") from None
        if (
            url.scheme not in ("http", "https")
            or not url.host
            or url.path not in ("", "/")
            or url.query
            or url.fragment
        ):
            raise ValueError("GENERIC_AGENT_ATTACHMENT_ORIGINS must list origins like https://s3.example.com")
        origins.add(attachment_origin(url))
    return frozenset(origins)


_DEFAULT_ATTACHMENT_ORIGINS = frozenset({attachment_origin(httpx.URL(DEFAULT_ATTACHMENT_ORIGINS))})


@dataclass(frozen=True)
class Settings:
    llm_base_url: str  # OpenAI-compatible base URL, e.g. https://llm-gw.example/v1
    mcp_base_url: str  # MCP server `x` is served at <mcp_base_url>/x
    allowed_models: frozenset[str]
    allowed_mcp_servers: frozenset[str]
    token_url: str  # Keycloak token endpoint
    client_id: str  # this agent's confidential Keycloak client
    client_auth: str = CLIENT_AUTH_EGRESS
    client_secret: str = ""
    gateway_audience: str = "agentgateway"
    default_system_prompt: str = "You are a helpful assistant."
    exchange_skew_seconds: int = 30  # re-exchange this long before the exchanged token expires
    # A turn carries its exchanged token for its whole length (model and MCP calls), so a cached token is reused only
    # while this much validity is left (capped at half the token's lifetime, so short lifetimes still cache).
    exchange_min_remaining_seconds: int = 600
    exchange_timeout_seconds: float = 10.0
    exchange_cache_size: int = 1024
    attachment_max_bytes: int = 32 << 20  # the harness upload limit; larger attachments are reported, not passed
    attachment_text_chars: int = 100_000  # text taken from one attachment; the rest is cut, with a marker
    attachment_fetch_timeout_seconds: float = 15.0
    attachment_allowed_origins: frozenset[str] = _DEFAULT_ATTACHMENT_ORIGINS  # empty allows any http(s) origin

    @classmethod
    def from_env(cls, env: Mapping[str, str] | None = None) -> Settings:
        env = os.environ if env is None else env

        def required(name: str) -> str:
            value = env.get(name, "").strip()
            if not value:
                raise ValueError(f"{name} is required")
            return value

        client_auth = env.get("GENERIC_AGENT_CLIENT_AUTH", CLIENT_AUTH_EGRESS)
        if client_auth not in (CLIENT_AUTH_SECRET, CLIENT_AUTH_EGRESS):
            raise ValueError(f"GENERIC_AGENT_CLIENT_AUTH must be {CLIENT_AUTH_SECRET!r} or {CLIENT_AUTH_EGRESS!r}")
        client_secret = env.get("GENERIC_AGENT_CLIENT_SECRET", "")
        if client_auth == CLIENT_AUTH_SECRET and not client_secret:
            raise ValueError("GENERIC_AGENT_CLIENT_SECRET is required when GENERIC_AGENT_CLIENT_AUTH=secret")
        allowed_models = _split(env.get("GENERIC_AGENT_ALLOWED_MODELS", ""))
        if not allowed_models:
            raise ValueError("GENERIC_AGENT_ALLOWED_MODELS must list at least one model")

        def number(name: str, default: float, cast: type) -> Any:
            try:
                value = cast(env.get(name, default))
            except ValueError:
                raise ValueError(f"{name} must be a number") from None
            if value <= 0:
                raise ValueError(f"{name} must be positive")
            return value

        return cls(
            llm_base_url=required("GENERIC_AGENT_LLM_BASE_URL").rstrip("/"),
            mcp_base_url=required("GENERIC_AGENT_MCP_BASE_URL").rstrip("/"),
            allowed_models=allowed_models,
            allowed_mcp_servers=_split(env.get("GENERIC_AGENT_ALLOWED_MCP_SERVERS", "")),
            token_url=required("GENERIC_AGENT_TOKEN_URL"),
            client_id=required("GENERIC_AGENT_CLIENT_ID"),
            client_auth=client_auth,
            client_secret=client_secret,
            gateway_audience=env.get("GENERIC_AGENT_GATEWAY_AUDIENCE", "agentgateway"),
            default_system_prompt=env.get("GENERIC_AGENT_DEFAULT_SYSTEM_PROMPT", cls.default_system_prompt),
            exchange_min_remaining_seconds=number(
                "GENERIC_AGENT_EXCHANGE_MIN_REMAINING_SECONDS", cls.exchange_min_remaining_seconds, int
            ),
            attachment_max_bytes=number("GENERIC_AGENT_ATTACHMENT_MAX_BYTES", cls.attachment_max_bytes, int),
            attachment_text_chars=number("GENERIC_AGENT_ATTACHMENT_TEXT_CHARS", cls.attachment_text_chars, int),
            attachment_fetch_timeout_seconds=number(
                "GENERIC_AGENT_ATTACHMENT_FETCH_TIMEOUT_SECONDS", cls.attachment_fetch_timeout_seconds, float
            ),
            attachment_allowed_origins=_origins(
                env.get("GENERIC_AGENT_ATTACHMENT_ORIGINS", DEFAULT_ATTACHMENT_ORIGINS)
            ),
        )

from __future__ import annotations

import time
from collections.abc import AsyncIterator
from dataclasses import dataclass
from typing import Any

import httpx
import pytest
from mocks import FakeGateway, FakeKeycloak, make_jwt, serve

from harness_generic_agent.app import build_local_app
from harness_generic_agent.exchange import TokenExchanger
from harness_generic_agent.settings import CLIENT_AUTH_SECRET, Settings

AGENT_CLIENT = "harness-generic-agent"


def user_token(sub: str = "user-1", **extra: Any) -> str:
    return make_jwt(
        {"sub": sub, "azp": "harness", "aud": ["agentgateway", AGENT_CLIENT], "exp": time.time() + 300, **extra}
    )


@dataclass
class Env:
    settings: Settings
    keycloak: FakeKeycloak
    gateway: FakeGateway
    agent_url: str


def make_settings(keycloak_url: str, gateway_url: str, **overrides: Any) -> Settings:
    values: dict[str, Any] = {
        "llm_base_url": f"{gateway_url}/v1",
        "mcp_base_url": f"{gateway_url}/mcp",
        "allowed_models": frozenset({"model-a", "model-b"}),
        "allowed_mcp_servers": frozenset({"echo", "gh", "stale"}),
        "token_url": f"{keycloak_url}/token",
        "client_id": AGENT_CLIENT,
        "client_auth": CLIENT_AUTH_SECRET,
        "client_secret": "s3cret",
        "attachment_allowed_origins": frozenset(),  # tests fetch from local mock servers; restriction has its own tests
    }
    return Settings(**{**values, **overrides})


@pytest.fixture
async def env(request: pytest.FixtureRequest) -> AsyncIterator[Env]:
    """Agent + fake Keycloak + fake gateway. Parametrize indirectly to override Settings fields."""
    keycloak, gateway = FakeKeycloak(client_id=AGENT_CLIENT), FakeGateway()
    async with serve(keycloak.app()) as kc_url, serve(gateway.app()) as gw_url:
        settings = make_settings(kc_url, gw_url, **getattr(request, "param", {}))
        agent = build_local_app(settings, TokenExchanger(settings))
        async with serve(agent) as agent_url:
            yield Env(settings, keycloak, gateway, agent_url)


async def send(
    env: Env,
    text: str,
    metadata: dict[str, Any] | None,
    token: str | None = "default",
    files: list[dict[str, Any]] | None = None,
) -> dict[str, Any]:
    """One A2A `SendMessage` to the agent, as the backend would send it. Returns the JSON-RPC result's task."""
    headers = {"A2A-Version": "1.0", "Content-Type": "application/json"}
    if token == "default":
        token = user_token()
    if token:
        headers["Authorization"] = f"Bearer {token}"
    message: dict[str, Any] = {"messageId": "m-1", "role": "ROLE_USER", "parts": [{"text": text}, *(files or [])]}
    if metadata is not None:
        message["metadata"] = metadata
    body = {"jsonrpc": "2.0", "id": 1, "method": "SendMessage", "params": {"message": message}}
    async with httpx.AsyncClient(timeout=60) as client:
        response = await client.post(env.agent_url + "/", json=body, headers=headers)
    payload = response.json()
    assert "result" in payload, payload
    return payload["result"]["task"]

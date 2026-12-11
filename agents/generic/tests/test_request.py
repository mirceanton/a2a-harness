from __future__ import annotations

import pytest

from harness_generic_agent.errors import HarnessError
from harness_generic_agent.request import METADATA_KEY, TurnConfig
from harness_generic_agent.settings import CLIENT_AUTH_SECRET, Settings

SETTINGS = Settings(
    llm_base_url="http://llm/v1",
    mcp_base_url="http://mcp/mcp",
    allowed_models=frozenset({"m1", "m2"}),
    allowed_mcp_servers=frozenset({"echo", "grafana"}),
    token_url="http://kc/token",
    client_id="agent",
    client_auth=CLIENT_AUTH_SECRET,
    client_secret="x",
)


def parse(config) -> TurnConfig:
    return TurnConfig.parse({METADATA_KEY: config}, SETTINGS)


def test_minimal_and_full_config() -> None:
    assert parse({"model": "m1"}) == TurnConfig("m1", (), SETTINGS.default_system_prompt)
    full = parse({"model": "m2", "mcpServers": ["grafana", "echo", "grafana"], "systemPrompt": "Be brief."})
    assert full == TurnConfig("m2", ("grafana", "echo"), "Be brief.")


@pytest.mark.parametrize(
    ("config", "code"),
    [
        ({"model": "other"}, "model_not_allowed"),
        ({"model": "m1", "mcpServers": ["other"]}, "mcp_server_not_allowed"),
        ({"model": "m1", "mcpServers": ["../admin"]}, "mcp_server_not_allowed"),
        ({"model": "m1", "mcpServers": ["echo/../x"]}, "mcp_server_not_allowed"),
        ({}, "invalid_request"),
        ({"model": 3}, "invalid_request"),
        ({"model": "m1", "mcpServers": "echo"}, "invalid_request"),
        ({"model": "m1", "systemPrompt": 3}, "invalid_request"),
        ({"model": "m1", "systemPrompt": "x" * 40_000}, "invalid_request"),
        ({"model": "m1", "temperature": 2}, "invalid_request"),
        ("m1", "invalid_request"),
    ],
)
def test_rejections(config, code) -> None:
    with pytest.raises(HarnessError) as error:
        parse(config)
    assert error.value.code == code


def test_missing_metadata() -> None:
    with pytest.raises(HarnessError) as error:
        TurnConfig.parse(None, SETTINGS)
    assert error.value.code == "invalid_request"


def test_settings_from_env() -> None:
    env = {
        "GENERIC_AGENT_LLM_BASE_URL": "https://llm/v1/",
        "GENERIC_AGENT_MCP_BASE_URL": "https://mcp/mcp/",
        "GENERIC_AGENT_ALLOWED_MODELS": "a, b",
        "GENERIC_AGENT_ALLOWED_MCP_SERVERS": "",
        "GENERIC_AGENT_TOKEN_URL": "https://kc/token",
        "GENERIC_AGENT_CLIENT_ID": "agent",
    }
    settings = Settings.from_env(env)
    assert settings.allowed_models == {"a", "b"} and settings.allowed_mcp_servers == frozenset()
    assert settings.llm_base_url == "https://llm/v1" and settings.client_auth == "egress"

    with pytest.raises(ValueError, match="ALLOWED_MODELS"):
        Settings.from_env({**env, "GENERIC_AGENT_ALLOWED_MODELS": " "})
    with pytest.raises(ValueError, match="CLIENT_SECRET"):
        Settings.from_env({**env, "GENERIC_AGENT_CLIENT_AUTH": "secret"})
    with pytest.raises(ValueError, match="TOKEN_URL"):
        Settings.from_env({k: v for k, v in env.items() if k != "GENERIC_AGENT_TOKEN_URL"})

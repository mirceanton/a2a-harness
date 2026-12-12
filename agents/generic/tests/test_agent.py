"""The whole agent over A2A against a fake Keycloak and a fake AgentGateway."""

from __future__ import annotations

from typing import Any

import pytest
from conftest import AGENT_CLIENT, Env, send, user_token
from mocks import claims_of

from harness_generic_agent.request import METADATA_KEY


def chat_config(**config: Any) -> dict[str, Any]:
    return {METADATA_KEY: {"model": "model-a", **config}}


def task_text(task: dict[str, Any]) -> str:
    texts = [p["text"] for a in task.get("artifacts", []) for p in a["parts"] if "text" in p]
    return "".join(texts)


async def test_chat_without_tools(env: Env) -> None:
    task = await send(env, "hi", chat_config())
    assert task["status"]["state"] == "TASK_STATE_COMPLETED", task
    assert "hello from model-a" in task_text(task)


def error_of(task: dict[str, Any]) -> dict[str, Any]:
    """The structured error in a failed task's status message (the data part)."""
    assert task["status"]["state"] == "TASK_STATE_FAILED", task
    data = [p["data"] for p in task["status"]["message"]["parts"] if "data" in p]
    assert len(data) == 1, task
    return data[0]["error"]


async def test_gateway_calls_carry_the_exchanged_token(env: Env) -> None:
    token = user_token("alice")
    task = await send(env, "use the tool", chat_config(mcpServers=["echo"]), token=token)

    assert task["status"]["state"] == "TASK_STATE_COMPLETED", task
    assert "tool said: echo: hi" in task_text(task)

    # One exchange, as this agent's client, for the gateway audience; the user token went in as the subject.
    assert len(env.keycloak.requests) == 1
    form = env.keycloak.requests[0]["form"]
    assert form["grant_type"] == "urn:ietf:params:oauth:grant-type:token-exchange"
    assert form["subject_token"] == token
    assert form["audience"] == "agentgateway"
    assert form["client_id"] == AGENT_CLIENT and form["client_secret"] == "s3cret"

    # Every model and MCP request used the exchanged token: sub = user, azp = act.sub = this agent.
    seen = {call["authorization"] for call in env.gateway.llm_calls} | set(env.gateway.mcp_calls["echo"])
    assert len(seen) == 1
    (sent,) = seen
    claims = claims_of(sent)
    assert sent != token
    assert (claims["sub"], claims["azp"], claims["act"]) == ("alice", AGENT_CLIENT, {"sub": AGENT_CLIENT})
    assert len(env.gateway.llm_calls) == 2  # the tool call, then the answer
    assert len(env.gateway.mcp_calls["echo"]) >= 3  # initialize, list, call


async def test_model_prompt_and_servers_come_from_each_message(env: Env) -> None:
    await send(env, "one", chat_config(systemPrompt="Be {terse}."))
    await send(env, "two", {METADATA_KEY: {"model": "model-b", "mcpServers": ["echo"]}})

    first, second = (c["body"] for c in env.gateway.llm_calls[:2])
    assert first["model"] == "model-a" and second["model"] == "model-b"
    assert first["messages"][0]["role"] == "system"
    assert first["messages"][0]["content"].startswith("Be {terse}.")  # braces are not ADK state variables
    assert not first.get("tools")
    assert any(t["function"]["name"] == "echo_echo" for t in second["tools"])  # prefixed with the server name
    assert second["messages"][0]["content"].startswith("You are a helpful assistant.")  # the default prompt


async def test_model_outside_the_allowlist_is_rejected(env: Env) -> None:
    task = await send(env, "hi", chat_config(model="forbidden-model"))

    assert error_of(task)["code"] == "model_not_allowed"
    assert not env.gateway.llm_calls and not env.keycloak.requests


async def test_mcp_server_outside_the_allowlist_is_rejected(env: Env) -> None:
    task = await send(env, "hi", chat_config(mcpServers=["echo", "secret-server"]))

    error = error_of(task)
    assert (error["code"], error["server"]) == ("mcp_server_not_allowed", "secret-server")
    assert not env.gateway.llm_calls and not env.keycloak.requests


async def test_missing_or_malformed_config_is_rejected(env: Env) -> None:
    assert error_of(await send(env, "hi", None))["code"] == "invalid_request"
    assert error_of(await send(env, "hi", {METADATA_KEY: {"mcpServers": []}}))["code"] == "invalid_request"
    assert error_of(await send(env, "hi", chat_config(mcpServers="echo")))["code"] == "invalid_request"


async def test_request_without_a_user_token_is_refused(env: Env) -> None:
    task = await send(env, "hi", chat_config(), token=None)

    assert error_of(task)["code"] == "unauthenticated"
    assert not env.keycloak.requests and not env.gateway.llm_calls


async def test_user_token_that_already_has_act_is_never_exchanged(env: Env) -> None:
    task = await send(env, "hi", chat_config(), token=user_token(act={"sub": "some-agent"}))

    assert error_of(task)["code"] == "delegated_token_refused"
    assert not env.keycloak.requests and not env.gateway.llm_calls


async def test_failed_exchange_is_reported_without_tokens(env: Env) -> None:
    env.keycloak.fail_with = (
        403,
        {"error": "access_denied", "error_description": "Client is not within the token audience"},
    )
    token = user_token()
    task = await send(env, "hi", chat_config(), token=token)

    error = error_of(task)
    assert error["code"] == "token_exchange_failed"
    assert "not within the token audience" in error["message"]
    assert token not in str(task)
    assert not env.gateway.llm_calls


async def test_not_connected_mcp_server_is_a_structured_error(env: Env) -> None:
    task = await send(env, "hi", chat_config(mcpServers=["gh"]))

    assert error_of(task) == {
        "code": "not_connected",
        "message": "gh is not connected: connect it in Connected apps first",
        "server": "gh",
        "connect_url": "https://harness.test/connect?gh",
    }
    assert task["status"]["message"]["parts"][0]["text"].startswith("gh is not connected")


async def test_upstream_401_from_an_mcp_server(env: Env) -> None:
    task = await send(env, "hi", chat_config(mcpServers=["stale"]))

    error = error_of(task)
    assert (error["code"], error["server"]) == ("upstream_unauthorized", "stale")


async def test_upstream_401_from_the_model_route(env: Env) -> None:
    env.gateway.llm_status = 401
    task = await send(env, "hi", chat_config())

    error = error_of(task)
    assert error["code"] == "session_expired" and "server" not in error


async def test_model_429_with_the_limiters_body_is_a_budget_error(env: Env) -> None:
    env.gateway.llm_status = 429
    env.gateway.llm_error_body = {
        "error": {"message": "budget_reached: daily", "type": "budget_reached", "code": "budget_reached"}
    }
    task = await send(env, "hi", chat_config())

    assert error_of(task) == {"code": "budget_reached", "message": "Budget reached"}


async def test_a_providers_429_with_the_gateways_advisory_headers_is_not_a_budget(env: Env) -> None:
    # While the limiter is deployed the gateway adds x-ratelimit-* to every response, a provider's 429 included.
    env.gateway.llm_status = 429
    env.gateway.llm_headers = {
        "x-ratelimit-limit": "2000000",
        "x-ratelimit-remaining": "1500000",
        "x-ratelimit-reset": "3600",
    }
    env.gateway.llm_error_body = {"error": {"message": "Rate limit reached for requests", "type": "rate_limit_error"}}
    task = await send(env, "hi", chat_config())

    assert error_of(task)["code"] == "model_rate_limited"


@pytest.mark.parametrize("env", [{"mcp_base_url": "http://127.0.0.1:9/mcp"}], indirect=True)
async def test_unreachable_mcp_server_fails_the_turn(env: Env) -> None:
    task = await send(env, "hi", chat_config(mcpServers=["echo"]))

    error = error_of(task)
    assert (error["code"], error["server"]) == ("mcp_unavailable", "echo")

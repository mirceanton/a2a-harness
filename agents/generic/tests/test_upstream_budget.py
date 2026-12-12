import httpx
import pytest

from harness_generic_agent.errors import BUDGET_REACHED, MODEL_RATE_LIMITED, SESSION_EXPIRED
from harness_generic_agent.upstream import ErrorSink, classify, response_hook


@pytest.mark.asyncio
async def test_model_429_is_recorded_without_exposing_response_body() -> None:
    sink = ErrorSink()
    request = httpx.Request("POST", "https://gateway.test/v1/chat/completions")
    response = httpx.Response(
        429, request=request, content=b"private provider detail", headers={"X-RateLimit-Remaining": "0"}
    )

    await response_hook("model example", None, sink)(response)

    assert len(sink.errors) == 1
    assert sink.errors[0].code == BUDGET_REACHED
    assert sink.errors[0].message == "Budget reached"
    assert classify("MCP server example", "example", 429, {}, b"") is None


def test_429_is_a_budget_only_with_the_rate_limit_services_signal() -> None:
    assert classify("model m", None, 429, {"X-RateLimit-Reset": "60"}, b"").code == BUDGET_REACHED
    assert classify("model m", None, 429, {}, b'{"error":"budget_reached"}').code == BUDGET_REACHED
    assert classify("model m", None, 429, {"x-ratelimit-limit-tokens": "1"}, b"{}").code == MODEL_RATE_LIMITED
    assert classify("model m", None, 429, {}, b"too many requests").code == MODEL_RATE_LIMITED


def test_401_on_the_model_route_is_an_expired_session_but_an_mcp_401_names_the_app() -> None:
    assert classify("model m", None, 401, {}, b"").code == SESSION_EXPIRED
    mcp = classify("MCP server gh", "gh", 401, {}, b"")
    assert mcp.code == "upstream_unauthorized" and mcp.server == "gh"

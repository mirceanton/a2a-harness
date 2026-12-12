import httpx
import pytest

from harness_generic_agent.errors import BUDGET_REACHED, MODEL_RATE_LIMITED, SESSION_EXPIRED
from harness_generic_agent.upstream import ErrorSink, classify, response_hook


@pytest.mark.asyncio
async def test_model_429_is_recorded_without_exposing_response_body() -> None:
    sink = ErrorSink()
    request = httpx.Request("POST", "https://gateway.test/v1/chat/completions")
    response = httpx.Response(
        429, request=request, content=b'{"error":{"code":"budget_reached","detail":"private"}}', headers=SPENT
    )

    await response_hook("model example", None, sink)(response)

    assert len(sink.errors) == 1
    assert sink.errors[0].code == BUDGET_REACHED
    assert sink.errors[0].message == "Budget reached"
    assert classify("MCP server example", "example", 429, {}, b"") is None


ADVISORY = {"X-RateLimit-Limit": "2000000", "X-RateLimit-Remaining": "1500000", "X-RateLimit-Reset": "3600"}
SPENT = {"X-RateLimit-Limit": "2000000", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "3600"}


def test_429_is_decided_by_the_body_first() -> None:
    limiter = b'{"error":{"message":"budget_reached: daily","type":"budget_reached","code":"budget_reached"}}'
    provider = b'{"error":{"message":"Rate limit reached for requests","type":"rate_limit_error"}}'
    assert classify("model m", None, 429, {}, limiter).code == BUDGET_REACHED
    assert classify("model m", None, 429, SPENT, limiter).code == BUDGET_REACHED
    # The gateway's advisory headers are on every response; a provider body means throttling whatever they say.
    assert classify("model m", None, 429, ADVISORY, provider).code == MODEL_RATE_LIMITED
    assert classify("model m", None, 429, SPENT, provider).code == MODEL_RATE_LIMITED
    assert classify("model m", None, 429, {}, b"too many requests").code == MODEL_RATE_LIMITED


def test_a_bare_429_is_a_budget_only_when_the_headers_show_the_allowance_spent() -> None:
    assert classify("model m", None, 429, SPENT, b"").code == BUDGET_REACHED
    assert classify("model m", None, 429, ADVISORY, b"").code == MODEL_RATE_LIMITED
    assert classify("model m", None, 429, {"x-ratelimit-limit-requests": "60"}, b"").code == MODEL_RATE_LIMITED
    assert classify("model m", None, 429, {"x-ratelimit-remaining": "soon"}, b"").code == MODEL_RATE_LIMITED
    assert classify("model m", None, 429, {}, b"").code == MODEL_RATE_LIMITED


def test_401_on_the_model_route_is_an_expired_session_but_an_mcp_401_names_the_app() -> None:
    assert classify("model m", None, 401, {}, b"").code == SESSION_EXPIRED
    mcp = classify("MCP server gh", "gh", 401, {}, b"")
    assert mcp.code == "upstream_unauthorized" and mcp.server == "gh"

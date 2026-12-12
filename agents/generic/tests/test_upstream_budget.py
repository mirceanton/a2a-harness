import httpx
import pytest

from harness_generic_agent.errors import BUDGET_REACHED
from harness_generic_agent.upstream import ErrorSink, classify, response_hook


@pytest.mark.asyncio
async def test_model_429_is_recorded_without_exposing_response_body() -> None:
    sink = ErrorSink()
    request = httpx.Request("POST", "https://gateway.test/v1/chat/completions")
    response = httpx.Response(429, request=request, content=b"private provider detail")

    await response_hook("model example", None, sink)(response)

    assert len(sink.errors) == 1
    assert sink.errors[0].code == BUDGET_REACHED
    assert sink.errors[0].message == "Budget reached"
    assert classify("MCP server example", "example", 429, {}, b"") is None

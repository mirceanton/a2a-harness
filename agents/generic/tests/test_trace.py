import httpx
import httpx2
import pytest
from opentelemetry import baggage, context, trace

from harness_generic_agent.agent import forward_trace


@pytest.mark.parametrize("request_type", [httpx.Request, httpx2.Request])
async def test_gateway_trace_propagation(request_type):
    span = trace.NonRecordingSpan(
        trace.SpanContext(
            trace_id=0x1234,
            span_id=0x5678,
            is_remote=True,
            trace_flags=trace.TraceFlags(trace.TraceFlags.SAMPLED),
        )
    )
    token = context.attach(baggage.set_baggage("untrusted", "value"))
    request = request_type("POST", "https://gateway.test/")
    try:
        with trace.use_span(span):
            await forward_trace(request)
    finally:
        context.detach(token)
    assert request.headers["traceparent"] == "00-00000000000000000000000000001234-0000000000005678-01"
    assert "baggage" not in request.headers

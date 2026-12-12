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


def test_trace_is_taken_from_the_request_headers_when_kagent_did_not_extract_it():
    from harness_generic_agent.agent import trace_from_headers

    tp = "00-0000000000000000000000000000abcd-0000000000001234-01"
    ctx = trace_from_headers({"Traceparent": tp, "baggage": "user=x"})
    assert ctx is not None
    span_context = trace.get_current_span(ctx).get_span_context()
    assert span_context.trace_id == 0xABCD and span_context.trace_flags.sampled
    assert trace_from_headers({"traceparent": "garbage"}) is None
    assert trace_from_headers({}) is None
    assert trace_from_headers(None) is None

    # An already extracted trace (Kagent's instrumentation) is not replaced.
    active = trace.NonRecordingSpan(trace.SpanContext(trace_id=0x1, span_id=0x2, is_remote=True))
    with trace.use_span(active):
        assert trace_from_headers({"traceparent": tp}) is None

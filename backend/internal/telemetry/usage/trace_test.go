package usage

import (
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestStartA2AUsesAnOwnedTrace(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	req := httptest.NewRequest("POST", "/agents/ai-agents/coordinator", nil)
	req.Header.Set("Traceparent", "00-0123456789abcdef0123456789abcdef-0123456789abcdef-00")
	ctx := propagation.TraceContext{}.Extract(req.Context(), propagation.HeaderCarrier(req.Header))
	out, span := StartA2A(req.WithContext(ctx), Attribution{
		Owner: "owner", Chat: "chat", Agent: "coordinator", Model: "requested-model", Source: "automation",
	})
	span.End()
	wire := propagation.TraceContext{}.Extract(req.Context(), propagation.HeaderCarrier(out.Header))
	actual := trace.SpanContextFromContext(wire)
	if !actual.IsSampled() || actual.TraceID() != span.SpanContext().TraceID() ||
		actual.TraceID() == trace.SpanContextFromContext(ctx).TraceID() {
		t.Fatal("wire context must use the new sampled trace, not the incoming parent")
	}
	if out.Header.Get("X-Harness-User") != "" || out.Header.Get("Baggage") != "" {
		t.Fatal("user attribution must stay in the Harness span")
	}
	ended := recorder.Ended()
	if len(ended) != 1 || ended[0].Name() != "harness.a2a" || ended[0].Parent().IsValid() {
		t.Fatalf("unexpected attribution root: %v", ended)
	}
	attrs := make(map[string]string)
	for _, attr := range ended[0].Attributes() {
		attrs[string(attr.Key)] = attr.Value.AsString()
	}
	if attrs["harness.owner_id"] != "owner" || attrs["harness.chat_id"] != "chat" ||
		attrs["harness.agent"] != "coordinator" || attrs["harness.model"] != "requested-model" ||
		attrs["harness.source"] != "automation" {
		t.Fatalf("unexpected attribution: %v", attrs)
	}
}

func TestStartA2ALeavesUnmarkedDispatchesUnmarked(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	req := httptest.NewRequest("POST", "/agents/ai-agents/coordinator", nil)
	_, span := StartA2A(req, Attribution{Owner: "owner", Chat: "chat", Agent: "coordinator"})
	span.End()
	for _, attr := range recorder.Ended()[0].Attributes() {
		if string(attr.Key) == "harness.source" {
			t.Fatal("an empty source must not emit a marker")
		}
	}
}

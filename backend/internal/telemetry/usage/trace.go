// Package usage attributes gateway model usage to an authenticated Harness chat.
package usage

import (
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// Attribution is populated by the tracker after looking up the owned chat.
// Only the trace context travels over HTTP; the identifiers live in our span.
type Attribution struct {
	Owner string
	Chat  string
	Agent string
	Model string
	// Source marks the dispatch kind ("chat" or "automation") for the usage
	// breakdown. Empty leaves the span unmarked; readers count it as a chat.
	Source string
}

// StartA2A starts a fresh, server-owned trace for an attributed request, so
// correlation never relies on a trace ID supplied by the browser or a JWT
// belonging to a delegated agent.
func StartA2A(req *http.Request, a Attribution) (*http.Request, trace.Span) {
	opts := []trace.SpanStartOption{
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("harness.agent", a.Agent)),
	}
	if a.Owner != "" && a.Chat != "" {
		opts = append(opts, trace.WithNewRoot(), trace.WithAttributes(
			attribute.String("harness.owner_id", a.Owner),
			attribute.String("harness.chat_id", a.Chat),
			attribute.String("harness.model", a.Model),
		))
		if a.Source != "" {
			opts = append(opts, trace.WithAttributes(attribute.String("harness.source", a.Source)))
		}
	}
	ctx, span := otel.Tracer("harness/usage").Start(req.Context(), "harness.a2a", opts...)
	req = req.Clone(ctx)
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(req.Header))
	return req, span
}

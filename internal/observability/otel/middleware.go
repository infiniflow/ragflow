package otel

import (
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/gin-gonic/gin"
)

const instrumentationName = "ragflow/internal/observability/otel"

// ServerMiddleware returns a gin middleware that starts a server span for each
// request. The span is named after the matched gin route template (e.g.
// "GET /api/v1/chats/:id") so high-cardinality path parameters do not create
// unbounded series in the trace backend.
//
// An inbound W3C traceparent header is extracted and the new span is made a
// child of the remote span. A malformed traceparent is silently ignored by the
// OTel propagator and results in a fresh root span.
//
// When the global TracerProvider is the no-op default (otel.enable: false),
// every span is a no-op and the middleware adds negligible overhead.
func ServerMiddleware() gin.HandlerFunc {
	tracer := otel.Tracer(instrumentationName)
	prop := otel.GetTextMapPropagator()

	return func(c *gin.Context) {
		// Extract remote trace context from inbound headers.
		ctx := prop.Extract(c.Request.Context(), propagation.HeaderCarrier(c.Request.Header))

		// Use the route template as the span name. For unmatched requests
		// FullPath() returns "" — fall back to just the method so span names
		// stay low-cardinality even for 404s.
		route := c.FullPath()
		spanName := c.Request.Method
		if route != "" {
			spanName = c.Request.Method + " " + route
		}

		ctx, span := tracer.Start(ctx, spanName,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				semconv.HTTPRequestMethodKey.String(c.Request.Method),
				semconv.HTTPRouteKey.String(route),
				attribute.String("http.host", c.Request.Host),
				attribute.String("net.peer.addr", c.ClientIP()),
			),
		)

		// Propagate the trace context so downstream calls (HTTP clients,
		// harness spans) can attach to this server span.
		c.Request = c.Request.WithContext(ctx)

		// Finalize the span in a deferred function so it also runs when a
		// handler panics. We re-panic after recording the error so the outer
		// gin recovery middleware still handles the request normally.
		defer func() {
			if r := recover(); r != nil {
				// Record 500 if headers haven't been written yet; otherwise
				// use the actual status already set by the handler.
				status := c.Writer.Status()
				if !c.Writer.Written() {
					status = 500
				}
				span.SetAttributes(semconv.HTTPResponseStatusCode(status))
				span.SetStatus(codes.Error, fmt.Sprintf("panic: %v", r))
				span.End()
				panic(r) // re-panic for gin.Recovery to handle
			}

			// Update span name to route template now that matched handlers
			// have run (FullPath is set by gin before handlers execute, but
			// re-applying here is safe and future-proof).
			if fp := c.FullPath(); fp != "" && fp != route {
				span.SetName(c.Request.Method + " " + fp)
				span.SetAttributes(semconv.HTTPRouteKey.String(fp))
			}

			status := c.Writer.Status()
			span.SetAttributes(semconv.HTTPResponseStatusCode(status))
			if status >= 500 {
				span.SetStatus(codes.Error, fmt.Sprintf("HTTP %d", status))
			} else {
				span.SetStatus(codes.Ok, "")
			}
			span.End()
		}()

		c.Next()
	}
}

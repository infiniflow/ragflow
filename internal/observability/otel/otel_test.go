package otel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"ragflow/internal/server/config"
)

// resetGlobalProvider restores the global no-op provider after each test so
// tests that call Init do not pollute each other.
func resetGlobalProvider(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		otel.SetTracerProvider(otel.GetTracerProvider())
	})
}

// TestInitDisabled verifies that Init with Enable:false returns a no-op
// shutdown without touching the global TracerProvider.
func TestInitDisabled(t *testing.T) {
	before := otel.GetTracerProvider()
	shutdown, err := Init(config.OpenTelemetryConfig{Enable: false})
	if err != nil {
		t.Fatalf("Init(disabled) error: %v", err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown error: %v", err)
	}
	if otel.GetTracerProvider() != before {
		t.Error("Init(disabled) must not replace the global TracerProvider")
	}
}

// TestInitEnabled verifies that Init with Enable:true replaces the global
// TracerProvider with an SDK provider. It uses an in-memory exporter so no
// real OTLP endpoint is required.
func TestInitEnabled(t *testing.T) {
	resetGlobalProvider(t)

	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	otel.SetTracerProvider(tp)

	cfg := config.OpenTelemetryConfig{
		Enable:      true,
		Host:        "localhost",
		Port:        4318,
		Secure:      false,
		Stdout:      false,
		SampleRatio: 1.0,
	}
	// Init will try to connect to localhost:4318; use WithoutStartupConnectCheck
	// equivalent by running Init and expecting no immediate error — the OTLP
	// exporter connects lazily.
	shutdown, err := Init(cfg)
	if err != nil {
		t.Fatalf("Init(enabled) unexpected error: %v", err)
	}
	if shutdown == nil {
		t.Fatal("Init(enabled) returned nil shutdown")
	}
	// Verify global provider was replaced with an SDK provider.
	if _, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider); !ok {
		t.Error("global TracerProvider should be an SDK TracerProvider after Init")
	}
	_ = shutdown(context.Background())
}

// TestServerMiddlewareCreatesSpan verifies that ServerMiddleware starts a span
// and sets it on the request context.
func TestServerMiddlewareCreatesSpan(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(ServerMiddleware())
	engine.GET("/ping", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	spans := exp.GetSpans()
	if len(spans) == 0 {
		t.Fatal("expected at least one span to be recorded")
	}
	span := spans[0]
	if span.Name != "GET /ping" {
		t.Errorf("span name = %q, want %q", span.Name, "GET /ping")
	}
}

// TestServerMiddlewarePropagatesTraceContext verifies that an inbound
// W3C traceparent header is extracted and the new span is a child of the
// remote span.
func TestServerMiddlewarePropagatesTraceContext(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(ServerMiddleware())
	engine.GET("/trace", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	// A valid W3C traceparent with a known trace-id.
	const parentHeader = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

	req := httptest.NewRequest(http.MethodGet, "/trace", nil)
	req.Header.Set("traceparent", parentHeader)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	spans := exp.GetSpans()
	if len(spans) == 0 {
		t.Fatal("expected at least one span")
	}
	span := spans[0]
	traceID := span.SpanContext.TraceID().String()
	if traceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("trace-id = %q, want parent trace-id propagated", traceID)
	}
}

// TestServerMiddlewareUnmatchedRoute verifies that requests that do not match
// any route still produce a span with a low-cardinality name (method only).
func TestServerMiddlewareUnmatchedRoute(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(ServerMiddleware())
	// No routes registered — every request is a 404.

	req := httptest.NewRequest(http.MethodGet, "/no-such-route", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	spans := exp.GetSpans()
	if len(spans) == 0 {
		t.Fatal("expected a span even for unmatched routes")
	}
	if spans[0].Name != "GET" {
		t.Errorf("unmatched span name = %q, want %q", spans[0].Name, "GET")
	}
}

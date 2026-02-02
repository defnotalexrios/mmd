// Package api provides the HTTP server and API handlers.
package api

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const instrumentationName = "github.com/alexrios/memed/internal/app/api"

// HTTPMetrics holds the metrics instruments for HTTP request tracking.
type HTTPMetrics struct {
	requestCounter   metric.Int64Counter
	requestDuration  metric.Float64Histogram
	requestsInFlight metric.Int64UpDownCounter
	tracer           trace.Tracer
}

// NewHTTPMetrics creates new HTTP metrics instruments.
func NewHTTPMetrics() (*HTTPMetrics, error) {
	meter := otel.Meter(instrumentationName)
	tracer := otel.Tracer(instrumentationName)

	requestCounter, err := meter.Int64Counter(
		"http.server.request.total",
		metric.WithDescription("Total number of HTTP requests"),
		metric.WithUnit("{request}"),
	)
	if err != nil {
		return nil, err
	}

	requestDuration, err := meter.Float64Histogram(
		"http.server.request.duration",
		metric.WithDescription("HTTP request duration in seconds"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10),
	)
	if err != nil {
		return nil, err
	}

	requestsInFlight, err := meter.Int64UpDownCounter(
		"http.server.active_requests",
		metric.WithDescription("Number of HTTP requests currently being processed"),
		metric.WithUnit("{request}"),
	)
	if err != nil {
		return nil, err
	}

	return &HTTPMetrics{
		requestCounter:   requestCounter,
		requestDuration:  requestDuration,
		requestsInFlight: requestsInFlight,
		tracer:           tracer,
	}, nil
}

// responseWriter wraps http.ResponseWriter to capture the status code.
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// Flush implements http.Flusher to support streaming responses.
// Delegates to the underlying ResponseWriter if it implements Flusher.
func (rw *responseWriter) Flush() {
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Hijack implements http.Hijacker to support WebSocket upgrades.
// Delegates to the underlying ResponseWriter if it implements Hijacker.
func (rw *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hijacker, ok := rw.ResponseWriter.(http.Hijacker); ok {
		return hijacker.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

// ReadFrom implements io.ReaderFrom to support sendfile optimization.
// Delegates to the underlying ResponseWriter if it implements ReaderFrom.
func (rw *responseWriter) ReadFrom(r io.Reader) (int64, error) {
	if readerFrom, ok := rw.ResponseWriter.(io.ReaderFrom); ok {
		return readerFrom.ReadFrom(r)
	}
	return io.Copy(rw.ResponseWriter, r)
}

// Middleware returns an HTTP middleware that records request metrics and traces.
func (m *HTTPMetrics) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		// Start span
		ctx, span := m.tracer.Start(ctx, r.Method+" "+r.URL.Path,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("http.method", r.Method),
				attribute.String("http.url", r.URL.String()),
				attribute.String("http.target", r.URL.Path),
				attribute.String("http.scheme", "http"),
				attribute.String("http.host", r.Host),
			),
		)
		defer span.End()

		// Track in-flight requests
		attrs := []attribute.KeyValue{
			attribute.String("http.method", r.Method),
			attribute.String("http.route", r.URL.Path),
		}
		m.requestsInFlight.Add(ctx, 1, metric.WithAttributes(attrs...))
		defer m.requestsInFlight.Add(ctx, -1, metric.WithAttributes(attrs...))

		// Wrap response writer to capture status code
		wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}

		start := time.Now()
		next.ServeHTTP(wrapped, r.WithContext(ctx))
		duration := time.Since(start).Seconds()

		// Record metrics with status code
		statusAttrs := make([]attribute.KeyValue, len(attrs)+1)
		copy(statusAttrs, attrs)
		statusAttrs[len(attrs)] = attribute.Int("http.status_code", wrapped.statusCode)
		m.requestCounter.Add(ctx, 1, metric.WithAttributes(statusAttrs...))
		m.requestDuration.Record(ctx, duration, metric.WithAttributes(statusAttrs...))

		// Update span with response info
		span.SetAttributes(attribute.Int("http.status_code", wrapped.statusCode))
	})
}

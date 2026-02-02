package middleware

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"
)

// requestIDKey is the context key for the request ID.
type requestIDKey struct{}

// RequestIDHeader is the HTTP header name for the request ID.
const RequestIDHeader = "X-Request-ID"

// RequestID returns middleware that generates a unique request ID for each request.
// The ID is stored in the request context and added to the response header.
// If an X-Request-ID header is present on the incoming request, it is used instead.
// When OpenTelemetry tracing is active, the trace ID is also added to log output
// for correlation between logs and distributed traces.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Use existing request ID if present, otherwise generate a new one
		requestID := r.Header.Get(RequestIDHeader)
		if requestID == "" {
			id, err := uuid.NewV7()
			if err != nil {
				// Fallback to random UUID if V7 fails
				id = uuid.New()
			}
			requestID = id.String()
		}

		// Add request ID to response header
		w.Header().Set(RequestIDHeader, requestID)

		// Store in context for downstream use
		ctx := context.WithValue(r.Context(), requestIDKey{}, requestID)

		// Add request ID and trace ID to all log output for this request
		// This enables correlation between logs and distributed traces
		logger := slog.Default().With("request_id", requestID)
		if span := trace.SpanFromContext(r.Context()); span.SpanContext().IsValid() {
			logger = logger.With("trace_id", span.SpanContext().TraceID().String())
		}
		ctx = ContextWithLogger(ctx, logger)

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequestIDFromContext retrieves the request ID from the context.
// Returns empty string if no request ID is set.
func RequestIDFromContext(ctx context.Context) string {
	if id, ok := ctx.Value(requestIDKey{}).(string); ok {
		return id
	}
	return ""
}

// loggerKey is the context key for the logger.
type loggerKey struct{}

// ContextWithLogger adds a logger to the context.
func ContextWithLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, logger)
}

// LoggerFromContext retrieves the logger from the context.
// Returns nil if no logger is set.
func LoggerFromContext(ctx context.Context) *slog.Logger {
	if logger, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok {
		return logger
	}
	return nil
}

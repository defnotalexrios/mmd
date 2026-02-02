package middleware

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// timeoutResponseWriter wraps http.ResponseWriter to prevent writes after timeout.
// It uses a mutex to ensure thread-safe access to the written flag.
type timeoutResponseWriter struct {
	http.ResponseWriter
	mu          sync.Mutex
	written     bool
	timedOut    bool
	wroteHeader bool
}

// WriteHeader implements http.ResponseWriter.WriteHeader with timeout protection.
func (tw *timeoutResponseWriter) WriteHeader(statusCode int) {
	tw.mu.Lock()
	defer tw.mu.Unlock()

	if tw.timedOut || tw.wroteHeader {
		return
	}
	tw.wroteHeader = true
	tw.written = true
	tw.ResponseWriter.WriteHeader(statusCode)
}

// Write implements http.ResponseWriter.Write with timeout protection.
func (tw *timeoutResponseWriter) Write(b []byte) (int, error) {
	tw.mu.Lock()
	defer tw.mu.Unlock()

	if tw.timedOut {
		// Return success but don't actually write - the client already received timeout response
		return len(b), nil
	}
	tw.written = true
	return tw.ResponseWriter.Write(b)
}

// Flush implements http.Flusher to support streaming responses.
// Passes through to the underlying ResponseWriter if it implements Flusher.
func (tw *timeoutResponseWriter) Flush() {
	if flusher, ok := tw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// markTimedOut marks the response as timed out, preventing further writes.
// Returns true if the timeout response should be written (handler hasn't written yet).
func (tw *timeoutResponseWriter) markTimedOut() bool {
	tw.mu.Lock()
	defer tw.mu.Unlock()

	tw.timedOut = true
	return !tw.written
}

// RequestTimeout returns an HTTP middleware that sets a timeout on the request context.
// Ensures requests don't hang indefinitely.
// Uses a thread-safe response wrapper to prevent race conditions between the handler
// goroutine and timeout handling.
func RequestTimeout(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()

			tw := &timeoutResponseWriter{ResponseWriter: w}

			// Channel to detect if handler completed
			done := make(chan struct{})

			go func() {
				defer func() {
					// Recover from panics to ensure done is always closed
					if rec := recover(); rec != nil {
						slog.Error("panic in timeout handler goroutine",
							"panic", rec,
							"path", r.URL.Path,
							"method", r.Method)
					}
					close(done)
				}()
				next.ServeHTTP(tw, r.WithContext(ctx))
			}()

			select {
			case <-done:
				// Handler completed normally
			case <-ctx.Done():
				// Timeout reached - check if we can still write a response
				if tw.markTimedOut() {
					slog.Warn("request timeout",
						"timeout", timeout,
						"path", r.URL.Path,
						"method", r.Method,
						"remote_addr", r.RemoteAddr)

					// Write directly to the underlying ResponseWriter (w), not through tw.
					// The wrapper (tw) has timedOut=true which blocks its WriteHeader,
					// but we need to write the 504 response to the client.
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusGatewayTimeout)
					if err := json.NewEncoder(w).Encode(map[string]string{
						"code":    "REQUEST_TIMEOUT",
						"message": "Request timed out",
					}); err != nil {
						slog.Error("failed to encode timeout response", "error", err)
					}
				} else {
					// Handler already started writing - log but don't interfere
					slog.Warn("request timeout after partial response",
						"timeout", timeout,
						"path", r.URL.Path,
						"method", r.Method,
						"remote_addr", r.RemoteAddr)
				}
				// Wait for handler goroutine to finish to prevent goroutine leak
				<-done
			}
		})
	}
}

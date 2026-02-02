package middleware

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"runtime/debug"
)

// Recovery returns an HTTP middleware that recovers from panics,
// logs the error with stack trace, and returns a 500 response.
func Recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				// Get request-scoped logger if available
				logger := LoggerFromContext(r.Context())
				if logger == nil {
					logger = slog.Default()
				}

				logger.Error("panic recovered",
					"panic", rec,
					"path", r.URL.Path,
					"method", r.Method,
					"stack", string(debug.Stack()))

				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				if err := json.NewEncoder(w).Encode(map[string]string{
					"code":    "INTERNAL_ERROR",
					"message": "An unexpected error occurred",
				}); err != nil {
					slog.Error("failed to encode panic response", "error", err)
				}
			}
		}()
		next.ServeHTTP(w, r)
	})
}

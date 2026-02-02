package middleware

import (
	"net/http"
)

// MaxBodySize returns an HTTP middleware that limits the request body size.
// Prevents memory exhaustion from large payloads.
// Uses http.MaxBytesReader which counts actual bytes during reading,
// working correctly for both regular and chunked transfers.
func MaxBodySize(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// MaxBytesReader counts real bytes during reading.
			// Returns error when limit is exceeded.
			// Automatically sets 413 status on the response.
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			next.ServeHTTP(w, r)
		})
	}
}

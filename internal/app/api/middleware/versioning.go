package middleware

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/alexrios/memed/internal/app/api/version"
)

// ErrorResponse represents a structured JSON error response.
type ErrorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Versioning returns middleware that handles API versioning via Accept header.
// - Parses "Accept: application/vnd.memed.v{N}+json"
// - Defaults to V1 if no vendor media type is specified
// - Returns 406 Not Acceptable for unsupported versions
func Versioning(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept := r.Header.Get("Accept")

		// If Accept header contains our vendor media type, parse version
		if v, found := version.ParseAcceptHeader(accept); found {
			if v < version.MinVersion || v > version.MaxVersion {
				slog.Warn("unsupported API version requested",
					"requested_version", v,
					"min_version", version.MinVersion,
					"max_version", version.MaxVersion,
					"path", r.URL.Path)

				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotAcceptable)
				if err := json.NewEncoder(w).Encode(ErrorResponse{
					Code:    "UNSUPPORTED_API_VERSION",
					Message: "API version v" + strconv.Itoa(int(v)) + " is not supported. Supported versions: v" + strconv.Itoa(int(version.MinVersion)) + " to v" + strconv.Itoa(int(version.MaxVersion)),
				}); err != nil {
					slog.Error("failed to encode version error response", "error", err)
				}
				return
			}
			// Use the requested version
			ctx := version.ContextWithVersion(r.Context(), v)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}

		// Default to current version for:
		// - No Accept header
		// - Accept: application/json
		// - Accept: */*
		ctx := version.ContextWithVersion(r.Context(), version.CurrentVersion)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

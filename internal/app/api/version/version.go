// Package version provides API version parsing and negotiation via Accept headers.
package version

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
)

// APIVersion represents an API version number.
type APIVersion int

const (
	// V1 is the first API version.
	V1 APIVersion = 1

	// CurrentVersion is the latest supported API version.
	CurrentVersion = V1

	// MinVersion is the minimum supported API version.
	MinVersion = V1

	// MaxVersion is the maximum supported API version.
	MaxVersion = V1
)

// VendorMediaType returns the vendor media type for this version.
// e.g., "application/vnd.memed.v1+json"
func (v APIVersion) VendorMediaType() string {
	return "application/vnd.memed.v" + strconv.Itoa(int(v)) + "+json"
}

type apiVersionKey struct{}

// FromContext retrieves the API version from the request context.
// Returns V1 if no version is set.
func FromContext(ctx context.Context) APIVersion {
	if v, ok := ctx.Value(apiVersionKey{}).(APIVersion); ok {
		return v
	}
	return V1
}

// ContextWithVersion returns a new context with the API version set.
func ContextWithVersion(ctx context.Context, v APIVersion) context.Context {
	return context.WithValue(ctx, apiVersionKey{}, v)
}

// versionRegex matches "application/vnd.memed.v{N}+json"
var versionRegex = regexp.MustCompile(`^application/vnd\.memed\.v(\d+)\+json$`)

// ParseAcceptHeader extracts the API version from the Accept header.
// Returns the version and true if found, or 0 and false if not found.
func ParseAcceptHeader(accept string) (APIVersion, bool) {
	matches := versionRegex.FindStringSubmatch(accept)
	if matches == nil {
		return 0, false
	}

	v, err := strconv.ParseInt(matches[1], 10, 64)
	if err != nil {
		return 0, false
	}

	return APIVersion(v), true
}

// SetVersionedContentType sets the Content-Type header to the versioned vendor media type.
func SetVersionedContentType(w http.ResponseWriter, ctx context.Context) {
	version := FromContext(ctx)
	w.Header().Set("Content-Type", version.VendorMediaType())
}

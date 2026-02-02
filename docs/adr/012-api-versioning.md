# ADR 012: API Versioning via Vendor Media Type

## Status

Accepted

## Context

APIs evolve over time. Changes include:
- Adding new fields (backward compatible).
- Changing response structure (breaking change).
- Deprecating endpoints.
- Modifying behavior.

We need a versioning strategy that:
1. Doesn't clutter URLs (`/v1/users` vs `/v2/users`).
2. Allows clients to explicitly request versions.
3. Provides sensible defaults for version-agnostic clients.
4. Is cache-friendly and HTTP-compliant.

Considered approaches:
- **URL path** (`/v1/users`, `/v2/users`): Simple but clutters URLs; requires client changes on version bump.
- **Query parameter** (`?version=1`): Non-standard; may conflict with actual query params.
- **Custom header** (`API-Version: 1`): Clean but non-standard; may not be supported by all clients.
- **Vendor media type** (`Accept: application/vnd.memed.v1+json`): HTTP standard (RFC 6839); content negotiation; clean URLs.

## Decision

Use **vendor media type versioning** via the `Accept` header.

### Implementation Details

**Vendor Media Type Format**:
```
application/vnd.memed.v{N}+json
```

Examples:
- `application/vnd.memed.v1+json` - Version 1 explicitly
- `application/json` or `*/*` - Defaults to current version

**Version Parsing**:
```go
// Regex matches "application/vnd.memed.v{N}+json"
versionRegex = regexp.MustCompile(`^application/vnd\.memed\.v(\d+)\+json$`)
```

**Behavior**:
1. Parse `Accept` header for vendor media type.
2. If found and version is supported: use that version.
3. If found but unsupported: return `406 Not Acceptable`.
4. If not found: default to current version (v1).

**Version Range Support**:
- `MinVersion` (v1): Oldest supported version.
- `MaxVersion` (v1): Newest supported version.
- `CurrentVersion` (v1): Default when no version specified.

**Error Response (Unsupported Version)**:
```json
{
  "code": "UNSUPPORTED_API_VERSION",
  "message": "API version v2 is not supported. Supported versions: v1 to v1"
}
```

**Context Propagation**:
- Version stored in request context via `version.ContextWithVersion()`
- Handlers retrieve version via `version.FromContext()` for version-specific logic

## Consequences

### Positive

- **Clean URLs**: No version prefixes in paths.
- **HTTP compliant**: Uses standard content negotiation.
- **Backward compatible**: Clients without version header get current behavior.
- **Cache-friendly**: Same URL, different representations based on Accept.
- **Version context**: Handlers can access version for conditional logic.
- **Explicit opt-in**: Clients must consciously request specific versions.

### Negative

- **Header required**: Clients must set `Accept` header for specific versions.
- **Less visible**: Version not obvious from URL alone.
- **Testing complexity**: Must test with different Accept headers.

### Future Considerations

When introducing v2:
1. Increment `MaxVersion` to 2.
2. Keep `MinVersion` at 1 (or deprecate v1).
3. Update middleware to route to v2 handlers.
4. Document migration path for v1 clients.

## Examples

### Request (explicit v1)
```bash
curl -H "Accept: application/vnd.memed.v1+json" \
  http://localhost:8080/users/123/segmentations
```

### Request (default version)
```bash
curl http://localhost:8080/users/123/segmentations
# or
curl -H "Accept: application/json" \
  http://localhost:8080/users/123/segmentations
```

### Response Headers
```
Content-Type: application/vnd.memed.v1+json
```

## References

- [RFC 6838 - Media Type Specifications](https://tools.ietf.org/html/rfc6838)
- [RFC 6839 - Additional Media Type Structured Syntax Suffixes](https://tools.ietf.org/html/rfc6839)
- [GitHub API Versioning](https://docs.github.com/en/rest/overview/media-types)
- [Stripe API Versioning](https://stripe.com/docs/api/versioning)

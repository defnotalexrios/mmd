# API Reference

## Endpoints

### GET /users/{user_id}/segmentations

Returns paginated segmentations for a user, grouped by type.

**Path Parameters:**
- `user_id` (required): Positive integer identifying the user

**Query Parameters:**
- `limit` (optional): Number of results to return (default: 100, max: 2000)
- `cursor` (optional): UUID v7 for pagination. Omit for first page.

**Response Structure:**

```json
{
  "user_id": 1,
  "specialties": [
    {"id": "019...", "name": "Cardiologia", "data": {...}}
  ],
  "drugs": [
    {"id": "019...", "name": "Aspirina", "data": {...}}
  ],
  "patients": [
    {"id": "019...", "name": "Paciente A", "data": {...}}
  ],
  "next_cursor": "019..."
}
```

**Response Codes:**
- **HTTP 200 OK**: User has segmentations (may have empty arrays for some types)
- **HTTP 204 No Content**: User has no segmentations at all (first page only, no body returned)

**Notes:**
- Results are nested by segmentation type (`specialties`, `drugs`, `patients`)
- Empty arrays are omitted from response
- `next_cursor` is only present when there are more results
- **Design Note**: The response uses a flat structure (grouping at top level) rather than a nested `segmentations` object for better RESTful resource representation and reduced payload nesting

### Health Endpoints

| Endpoint | Purpose |
|----------|---------|
| `GET /health` | Basic health check |
| `GET /health/live` | Kubernetes liveness probe |
| `GET /health/ready` | Kubernetes readiness probe (checks database) |

**Readiness Response Structure** (`/health/ready`):

```json
{
  "status": "healthy",
  "db_latency_ms": 2,
  "circuit_breaker": "closed",
  "feature_flags": "enabled"
}
```

| Field | Description |
|-------|-------------|
| `status` | `healthy` or `unhealthy` |
| `message` | Error details (only when unavailable) |
| `db_latency_ms` | Database ping latency in milliseconds |
| `circuit_breaker` | `closed`, `open`, or `half-open` |
| `feature_flags` | `enabled`, `disabled`, or error state |

## Pagination

- **Cursor format**: UUID v7 (time-ordered)
- **First page**: Omit `cursor` parameter
- **Next pages**: Use `next_cursor` from previous response
- **Performance**: O(1) at any depth due to cursor-based design

## Error Codes

| Code | HTTP Status | Description |
|------|-------------|-------------|
| `INVALID_USER_ID` | 400 | user_id must be a positive integer |
| `INVALID_LIMIT` | 400 | limit must be 1-2000 |
| `INVALID_CURSOR` | 400 | cursor must be a valid UUID |
| `RATE_LIMITED` | 429 | Too many requests from this IP |
| `SERVICE_UNAVAILABLE` | 503 | Database temporarily unavailable (circuit breaker open) |
| `TIMEOUT` | 504 | Request timed out |
| `DATABASE_ERROR` | 500 | Internal database error |

**Error Response Format:**

```json
{
  "code": "INVALID_USER_ID",
  "message": "user_id must be a positive integer"
}
```

## Versioning

API versioning via Accept header:

```
Accept: application/vnd.memed.v1+json
```

If no vendor media type is specified, defaults to the current version (v1).

## Caching

Responses include `Cache-Control: private, max-age=300` for 5-minute client-side caching.

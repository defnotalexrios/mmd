# Operations Guide

## Health Checks

| Endpoint | Purpose | Checks |
|----------|---------|--------|
| `GET /health` | Basic health | Returns 200 if server is running |
| `GET /health/live` | Liveness probe | Returns 200 if server is alive |
| `GET /health/ready` | Readiness probe | Returns 200 if database is reachable |

Use `/health/ready` for Kubernetes readiness probes to avoid routing traffic to instances with database connectivity issues.

## Observability

### OpenTelemetry Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `OTEL_ENABLED` | `false` | Enable OpenTelemetry export |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `localhost:4318` | OTLP HTTP endpoint (traces, metrics, logs) |
| `OTEL_SERVICE_NAME` | `memed-api` | Service name in traces and logs |
| `OTEL_SERVICE_VERSION` | `1.0.0` | Service version in traces and logs |

### Metrics Export

When `OTEL_ENABLED=true`, metrics are exported via OTLP push to the configured endpoint.
The application uses a periodic reader with a 5-second interval to batch and push metrics
to the OTel Collector, which forwards them to Mimir.

### Grafana Dashboard

A pre-configured dashboard "Memed Overview" is auto-provisioned at startup.

Access: `http://localhost:3001/d/memed-overview/memed-overview` or run `mise run grafana`

Dashboard panels:
- **HTTP Overview**: Request rate, latency percentiles (p50/p95/p99), error rate, active requests (max)
- **Database Health**: Query rate, query latency, connection pool, circuit breaker status
- **Business Metrics**: Segmentations returned by type, queries by type, top users

**Note**: The "Active Requests" panel may show 0 for fast services (p95 < 10ms) because Prometheus scrapes every 5s and requests complete between scrapes. This is a known limitation of pull-based metrics with rapidly changing gauges.

### HTTP Metrics

| Metric | Type | Description |
|--------|------|-------------|
| `http.server.request.total` | Counter | Total HTTP requests |
| `http.server.request.duration` | Histogram | Request duration (seconds) |
| `http.server.active_requests` | Gauge | In-flight requests |

Labels: `http.method`, `http.route`, `http.status_code`

### Database Metrics

| Metric | Type | Description |
|--------|------|-------------|
| `db.query.total` | Counter | Total database queries |
| `db.query.duration` | Histogram | Query duration (seconds) |
| `db.pool.connections` | Gauge | Connection pool state |
| `db.circuit_breaker.state` | Gauge | Circuit breaker (0=closed, 1=open) |

Labels: `db.operation`, `db.success`, `state` (for pool: total/idle/acquired)

## Rate Limiting

Per-IP token bucket rate limiter protects against abuse.

| Variable | Default | Description |
|----------|---------|-------------|
| `RATE_LIMIT_RPS` | `2000` | Requests per second per IP |
| `RATE_LIMIT_BURST` | `100` | Maximum burst size |
| `TRUST_PROXY` | `false` | Trust X-Forwarded-For header |

**Response when limited:**
- HTTP 429 Too Many Requests
- `Retry-After: 1` header
- Error code: `RATE_LIMITED`

**IP Extraction:**
- Default: Uses `RemoteAddr` (safe)
- With `TRUST_PROXY=true`: Checks `X-Forwarded-For` and `X-Real-IP` headers

## Resilience

### Retry Policy

Database queries automatically retry on transient failures:

| Variable | Default | Description |
|----------|---------|-------------|
| `MAX_RETRIES` | `3` | Maximum retry attempts |
| `RETRY_BACKOFF` | `100ms` | Initial backoff delay |

- Backoff: Exponential with 20% jitter
- Max delay: 10 seconds

### Circuit Breaker

Prevents cascade failures when database is unhealthy:
- Opens after 5 consecutive failures (`CIRCUIT_THRESHOLD`)
- Stays open for 30 seconds (`CIRCUIT_TIMEOUT`)
- Returns `SERVICE_UNAVAILABLE` (503) when open

### Timeout Budget

Request timeout must accommodate potential retries:
```
QueryTimeout * (MaxRetries + 1) <= RequestTimeout
```

Default: 5s * 4 = 20s < 25s (RequestTimeout)

## Security Headers

All responses include:
- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `X-XSS-Protection: 1; mode=block`
- `Referrer-Policy: strict-origin-when-cross-origin`

## Request Tracking

All responses include an `X-Request-ID` header for request correlation:

```
X-Request-ID: 550e8400-e29b-41d4-a716-446655440000
```

- Generated automatically for each request if not provided
- Propagated to logs and OpenTelemetry traces
- Clients can provide their own ID via the `X-Request-ID` request header
- Use for debugging and support ticket correlation

## Request Size Limits

| Variable | Default | Description |
|----------|---------|-------------|
| `SERVER_MAX_BODY_SIZE` | `1048576` (1MB) | Maximum HTTP request body size |

Requests exceeding the limit receive HTTP 413 Request Entity Too Large.

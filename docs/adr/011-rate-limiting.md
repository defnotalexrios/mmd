# ADR 011: Per-IP Token Bucket Rate Limiting

## Status

Accepted

## Context

The API needs protection against abuse, whether malicious (DDoS, scraping) or accidental (runaway clients, infinite loops). Rate limiting requirements:

1. **Fairness**: One abusive client shouldn't affect others.
2. **Performance**: Minimal overhead on request path.
3. **Scalability**: Works in single-instance deployments (current scope).
4. **Observability**: Track rate limit hits for alerting.

Considered approaches:
- **Global rate limit**: Simple but unfair (shared quota).
- **Per-IP rate limit**: Fair, isolates abusive clients.
- **Per-user rate limit**: Requires authentication (not all endpoints).
- **Distributed rate limit**: Redis-based, needed for multi-instance (future).

## Decision

Use **per-IP token bucket rate limiting** with in-memory tracking.

### Implementation Details

**Algorithm**: Token bucket (via `golang.org/x/time/rate`)
- **Rate**: 2000 requests/second (configurable via `RATE_LIMIT_RPS`).
- **Burst**: 100 requests (configurable via `RATE_LIMIT_BURST`).
- **Cleanup TTL**: 10 minutes for idle clients.

**Client Identification**:
- By default: Uses `RemoteAddr` only (secure, no spoofing risk).
- With `TRUST_PROXY=true`: Checks `X-Forwarded-For` and `X-Real-IP` headers.
  - Validates IP format before accepting.
  - Takes leftmost IP from `X-Forwarded-For` (original client).

**Memory Management**:
- `sync.Map` for concurrent access.
- Background cleanup goroutine removes stale limiters.
- Context cancellation stops cleanup on shutdown.

**Response on Limit**:
```json
{
  "code": "RATE_LIMITED",
  "message": "Too many requests. Please retry after 1 second."
}
```
With headers:
- `Retry-After: 1`
- `Content-Type: application/json`

## Consequences

### Positive

- **Fair isolation**: Each IP gets independent quota.
- **Fast path**: `sync.Map` load is O(1), `Allow()` is lock-free.
- **Configurable**: RPS, burst, and proxy trust via environment.
- **Secure by default**: Only trusts `RemoteAddr`, prevents IP spoofing.
- **Automatic cleanup**: No memory leak from abandoned IPs.

### Negative

- **Single-instance only**: IPs counted per instance (acceptable for current scale).
- **Not persistent**: Restart clears all limiters.
- **IPv6 considerations**: Full IPv6 addresses may consume more memory.

### Future Considerations

For multi-instance deployments, consider:
- Redis-backed rate limiting (e.g., `go-redis/redis_rate`).
- Consistent hashing to rate limiter nodes.
- Client-based rate limiting via 429 + Retry-After backoff.

## Configuration

```bash
# Rate limiting
RATE_LIMIT_RPS=2000        # Requests per second per IP
RATE_LIMIT_BURST=100       # Burst capacity per IP
TRUST_PROXY=false          # Trust X-Forwarded-For headers
```

## References

- [Token Bucket Algorithm](https://en.wikipedia.org/wiki/Token_bucket)
- [golang.org/x/time/rate](https://pkg.go.dev/golang.org/x/time/rate)
- [OWASP Rate Limiting](https://cheatsheetseries.owasp.org/cheatsheets/Denial_of_Service_Cheat_Sheet.html#rate-limiting)

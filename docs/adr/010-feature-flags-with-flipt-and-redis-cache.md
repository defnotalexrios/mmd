# ADR 010: Feature Flags with Flipt and Redis Cache

## Status
Accepted

## Context

As the Memed API scales, we need mechanisms to:

1. **Deploy safely**: Release features gradually without risking all users.
2. **Roll back instantly**: Disable problematic features without redeploying.
3. **Improve performance**: Cache frequently accessed data to reduce a database load.
4. **Test in production**: Enable features for a subset of users to validate behavior.

We evaluated several approaches for feature flags and caching.

## Decision

Implement a **Flipt-based feature flag system** with **Redis cache** integration.

### Architecture

```
┌─────────────┐  polling   ┌──────────────┐     ┌─────────────┐
│   Flipt     │───────────▶│ Local WASM   │────▶│    Redis    │
│  (Server)   │  (30s)     │  Evaluation  │     │   Cache     │
│   :8081     │            │  (in-memory) │     │   :6379     │
└─────────────┘            └──────────────┘     └─────────────┘
                                  │
                                  ▼ (µs latency)
                          ┌─────────────────┐
                          │ CachedUsecase   │
                          │  - Cache hit    │
                          │  - Cache miss   │
                          │  - DB fallback  │
                          └─────────────────┘
```

### Components

| Component | Technology | Purpose |
|-----------|-----------|---------|
| Feature Flags | Flipt | Enable/disable features per user |
| Cache | Redis | Store segmentation queries |
| Client | flipt-client-go (WASM) | Local evaluation with background sync |
| Cache Pattern | Cache-aside | Read-through, write-behind |

## Consequences

### Positive

- **Gradual Rollout**: Enable cache for 10% → 50% → 100% of users.
- **Instant Rollback**: Disable cache via Flipt UI without redeploy.
- **Performance**: Sub-millisecond cache hits vs ~10ms database queries.
- **Resilience**: Works without Redis or Flipt (graceful degradation).
- **Observability**: Cache hit/miss metrics via OpenTelemetry.

### Negative

- **Infrastructure**: Additional services (Flipt, Redis) to maintain.
- **Complexity**: Cache invalidation logic.
- **Consistency**: Stale data risk (mitigated by TTL).

### Trade-offs

| Aspect | Choice | Alternative | Rationale |
|--------|--------|-------------|-----------|
| Flag Service | Flipt | LaunchDarkly, custom | Open source, self-hosted, free |
| Cache Store | Redis | Memcached, in-memory | Persistence, rich data types |
| Pattern | Cache-aside | Write-through, read-through | Simpler, better control |
| Client | flipt-client-go (WASM) | HTTP, gRPC | Local evaluation (~µs), no per-request network calls |

## Implementation

### Feature Flag Keys

```go
const (
    // Enable Redis caching for segmentation queries
    FlagEnableRedisCache = "enable-redis-cache"
)
```

The `enable-redis-cache` flag controls the cache-aside pattern for segmentation queries. When enabled:
1. Cache is checked first for user segmentations.
2. Cache misses query the database.
3. Results are stored in cache asynchronously.

### Configuration

```bash
# Feature Flags (using flipt-client-go with local WASM evaluation)
export FLIPT_ENABLED=true
export FLIPT_ADDR=http://localhost:8081
export FLIPT_NAMESPACE=default           # Flipt namespace for flag isolation
export FLIPT_UPDATE_INTERVAL=30s         # How often to sync flag state from server

# Redis Cache
export REDIS_ENABLED=true
export REDIS_ADDR=localhost:6379
export REDIS_TTL=5m
```

**How the Flipt client works:**
1. On startup, fetches all flag state from the Flipt server.
2. Stores flag rules in memory using WASM-based evaluation engine.
3. Polls for updates every `FLIPT_UPDATE_INTERVAL` (default: 30s).
4. All `IsEnabledForUser` calls evaluate locally with ~µs latency (no network call).

### Cache Key Strategy

```go
// First page for user 123
segmentations:user:123:first

// Second page (with cursor)
segmentations:user:123:cursor:abc-def-...
```

### Rollout Strategy

| Phase | Percentage | Duration | Validation |
|-------|-----------|----------|------------|
| 1 | 5% | 1 day | Error rates, latency |
| 2 | 25% | 2 days | Hit rate > 80% |
| 3 | 50% | 3 days | Performance metrics |
| 4 | 100% | - | Full rollout |

## Code Example

```go
// Check if cache is enabled for this user
if u.shouldUseCache(ctx, userID) {
    // Try cache first
    cached, err := u.cache.Get(ctx, cacheKey)
    if cached != nil {
        return u.fromCached(cached), nil  // Cache hit!
    }

    // Cache miss - query database
    output, err := u.Usecase.GetUserSegmentations(ctx, input)
    if err != nil {
        return output, err
    }

    // Store in cache asynchronously (don't block response)
    // Uses independent context to avoid cancellation when request completes
    go func() {
        ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
        defer cancel()

        if err := u.cache.Set(ctx, cacheKey, u.toCached(userID, &output), ttl); err != nil {
            slog.Warn("cache set failed", "error", err, "user_id", userID)
        }
    }()

    return output, nil
}

// Feature flag disabled - use database
return u.Usecase.GetUserSegmentations(ctx, input)
```

**Cache write considerations**:
- Uses `context.Background()` with short timeout to avoid inheriting request cancellation.
- Logs failures but doesn't block the response (cache is best-effort).
- 100ms timeout prevents goroutine buildup if Redis is slow.

## Docker Compose Integration

```yaml
services:
  flipt:
    image: flipt/flipt:latest
    ports:
      - "8081:8080"
    environment:
      - FLIPT_STORAGE_TYPE=sqlite
    volumes:
      - flipt_data:/var/opt/flipt

  redis:
    image: redis:7-alpine
    ports:
      - "6379:6379"
    volumes:
      - redis_data:/data
```

## Monitoring

### Key Metrics

| Metric | Source | Alert Threshold |
|--------|--------|-----------------|
| Cache Hit Rate | Redis | < 70% |
| Cache Miss Rate | Redis | > 30% |
| Flag Sync Failures | Flipt Client | > 0 (background sync to server) |
| Redis Connection Errors | Redis | > 0 |

Note: Flag evaluation latency is not monitored as it happens locally (~µs) via WASM.

### Dashboards

- Cache hit/miss ratio by user segment.
- Feature flag evaluation counts.
- Redis memory usage.
- Cache invalidation events.

## Future Work

1. **Distributed Caching**: Redis Cluster for multi-instance deployments.
2. **Smart Invalidation**: Invalidate by user + segmentation type.
3. **A/B Testing**: Use Flipt for experiments beyond caching.
4. **Circuit Breaker**: Disable cache if Redis is unhealthy.

## References

- [Flipt Documentation](https://www.flipt.io/docs)
- [Redis Caching Patterns](https://redis.io/docs/manual/client-side-caching/)
- [Cache-Aside Pattern](https://docs.microsoft.com/en-us/azure/architecture/patterns/cache-aside)

## Changelog

| Date | Change | Author |
|------|--------|--------|
| 2026-02-01 | Initial ADR | Platform Team |
| 2026-02-02 | Migrated to flipt-client-go SDK with local WASM evaluation | Platform Team |

# ADR 009: Feature Flags for Safe Deployments

## Status

Superseded by ADR-010 (Flipt-based feature flags)

## Context

Deploying changes to production carries risk. We need mechanisms to:

1. **Reduce blast radius**: If a feature causes issues, disable it quickly.
2. **Test in production**: Enable features for a subset of users.
3. **Decouple deployment from release**: Deploy code, enable features later.
4. **Rollback without redeploy**: Disable features via configuration.

Without feature flags, every deployment is an all-or-nothing risk.

## Decision

~~Implement a **simple feature flag system** using environment variables.~~

**Update**: The initial decision was to use environment variables for a simple approach. However, we later adopted a more robust solution with Flipt (see ADR-010). This ADR is retained for historical context.

### Original Scope (Environment Variable Approach)

This was intentionally lightweight:
- **Global flags** (not per-user).
- **Boolean states** (enabled/disabled).
- **Environment-based** (no external service).
- **Runtime mutable** (can toggle without restart).

### Original Flag Definitions

```go
const (
    EnableBusinessMetrics  Flag = "enable_business_metrics"  // Default: true
    EnableCacheLayer       Flag = "enable_cache_layer"       // Default: false
    EnableStrictValidation Flag = "enable_strict_validation" // Default: false
    EnableDetailedTracing  Flag = "enable_detailed_tracing"  // Default: true
)
```

### Actual Implementation

The system now uses **Flipt** for feature flags with **Redis** caching:
- `enable-redis-cache`: Controls cache-aside pattern for segmentation queries.
- Per-user targeting for gradual rollouts.
- HTTP API for flag evaluation.

See ADR-010 for the current implementation details.

## Rationale for Original Approach

| Approach | Complexity | Cost | Suitability |
|----------|-----------|------|-------------|
| **Env vars (original)** | Low | Free | Small team, simple needs |
| LaunchDarkly/etc | High | $$$ | Large org, complex targeting |
| Config service | Medium | $ | Medium org, dynamic config |

## Consequences

### Positive

- **Fast rollback**: Disable features without redeploying.
- **Safe experimentation**: Test new features in production.
- **Progressive rollouts**: Enable for testing, then everyone.
- **Reduced risk**: Features can be toggled independently.

### Negative

- **Code complexity**: Conditional logic throughout codebase.
- **Testing burden**: Must test both enabled and disabled states.
- **Documentation**: Need to document flag purposes and lifecycles.

## Current Implementation (Flipt + Redis)

The production system uses:
- **Flipt** (port 8081): Feature flag service with per-user targeting.
- **Redis** (port 6379): Cache for segmentation queries.
- **Flag key**: `enable-redis-cache`.

Configuration:
```bash
# Feature Flags
export FLIPT_ENABLED=true
export FLIPT_ADDR=http://localhost:8081

# Redis Cache
export REDIS_ENABLED=true
export REDIS_ADDR=localhost:6379
export REDIS_TTL=5m
```

## Best Practices

1. **Default to safe**: New features default to disabled.
2. **Timebox flags**: Schedule cleanup after 2-4 weeks.
3. **Document purpose**: Every flag needs a reason.
4. **Monitor impact**: Track metrics when toggling flags.
5. **Avoid nesting**: Don't create flag dependencies.

## References

- [ADR-010: Feature Flags with Flipt and Redis Cache](./010-feature-flags-with-flipt-and-redis-cache.md)
- [Feature Toggles (Martin Fowler)](https://martinfowler.com/articles/feature-toggles.html)

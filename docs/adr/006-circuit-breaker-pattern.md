# ADR 006: Circuit Breaker for Database Resilience

## Status
Accepted

## Context

When the database becomes unavailable or slow:
- Requests queue up waiting for timeouts.
- Thread pools saturate.
- Cascading failures can take down the entire service.
- Clients experience long delays before receiving errors.

## Decision

Implement the **Circuit Breaker pattern** using `failsafe-go` to fail fast when the database is unhealthy.

Configuration:
```go
// Open after 5 consecutive failures
cb := circuitbreaker.NewBuilder().
    WithFailureThreshold(5).
    WithDelay(30 * time.Second). // Stay open for 30s
    Build()
```

States:
- **Closed**: Normal operation, requests pass through.
- **Open**: Fast-fail all requests (503 Service Unavailable).
- **Half-Open**: Test if service recovered after delay.

## Consequences

### Positive

- **Fail fast**: Clients get immediate 503 instead of waiting for timeout.
- **Self-healing**: Automatic recovery when database comes back.
- **Resource protection**: Prevents thread pool exhaustion.
- **Observability**: Clear state transitions logged and metrics exposed.

### Negative

- Additional complexity in error handling.
- Potential for false positives during transient issues.
- Requires tuning threshold and timeout values.

## Integration

The circuit breaker wraps database operations:

```go
// Policies execute right-to-left: cb wraps retry wraps operation
// Request flow: Circuit Breaker → Retry → Database Query
executor := failsafe.With(retry, cb)
result, err := executor.WithContext(ctx).Get(func() (T, error) {
    return db.Query(...)
})
```

**Policy composition** (failsafe-go applies policies in reverse order):
- **Circuit breaker (outer)**: Opens after 5 consecutive failures, fast-fails all requests.
- **Retry (inner)**: Retries transient failures up to 3 times with exponential backoff.

When the circuit is open, no retries are attempted - requests fail immediately.

## State Machine

```
┌─────────┐  5 failures   ┌─────────┐   30s timeout   ┌─────────┐
│ CLOSED  │──────────────▶│  OPEN   │────────────────▶│HALF-OPEN│
│ (normal)│               │(fast    │                 │ (test)  │
└─────────┘◀──────────────┘  fail)   │                 └────┬────┘
     ▲                               │                      │
     │         success               │                   test
     └───────────────────────────────┘                 request
                                                             │
                        └────────────────────────────────────┘
                                      failure
```

## Monitoring

Metric: `db.circuit_breaker.state` (0=closed, 1=open)

Alerts:
- Circuit breaker opened (immediate).
- Circuit breaker stays open > 5 minutes (critical).

## References

- [Release It! - Circuit Breaker Pattern](https://pragprog.com/titles/mnee2/release-it/)
- [Microsoft Azure - Circuit Breaker Pattern](https://docs.microsoft.com/en-us/azure/architecture/patterns/circuit-breaker)
- [failsafe-go Circuit Breaker](https://github.com/failsafe-go/failsafe-go#circuit-breaker)

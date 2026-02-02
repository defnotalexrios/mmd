# Resilience Configuration Rationale

This document explains the resilience configuration parameters and the reasoning behind default values.

## Configuration Overview

| Parameter | Default | Environment Variable |
|-----------|---------|----------------------|
| QueryTimeout | 5s | `QUERY_TIMEOUT` |
| MaxRetries | 3 | `MAX_RETRIES` |
| RetryBackoff | 100ms | `RETRY_BACKOFF` |
| CircuitThreshold | 5 | `CIRCUIT_THRESHOLD` |
| CircuitTimeout | 30s | `CIRCUIT_TIMEOUT` |
| RateLimitRPS | 2000 | `RATE_LIMIT_RPS` |
| RateLimitBurst | 100 | `RATE_LIMIT_BURST` |

## Parameter Details

### Query Timeout (5s)

**Purpose:** Maximum time for a single database query attempt.

**Rationale:**
- Our paginated queries typically complete in <50ms with proper indexes
- 5s allows for temporary database load spikes
- Must be short enough to fit multiple retries within RequestTimeout (25s)
- Formula: `QueryTimeout * (MaxRetries + 1) <= RequestTimeout`
- With defaults: `5s * 4 = 20s <= 25s` ✓

**Tuning:**
- Decrease for latency-sensitive workloads (API calls)
- Increase for batch operations (imports) or complex queries

### Max Retries (3)

**Purpose:** Number of retry attempts after the initial failure.

**Rationale:**
- 3 retries (4 total attempts) covers most transient failures
- More retries add latency without significant reliability gains
- Works with exponential backoff: 100ms → 200ms → 400ms → 800ms
- Total worst-case wait: ~1.5s of backoff + 4 × 5s queries = ~21.5s

**Tuning:**
- Increase for unreliable networks or database connections
- Decrease if fast failure is preferred over resilience

### Retry Backoff (100ms)

**Purpose:** Initial delay before first retry, grows exponentially up to 10s.

**Rationale:**
- 100ms gives the database time to recover from brief overload
- Exponential growth prevents retry storms during outages
- Jitter factor (20%) prevents thundering herd on retry
- Backoff progression: 100ms → 200ms → 400ms → 800ms → 1.6s → ...

**Tuning:**
- Increase for databases with longer recovery times
- Decrease for very low latency requirements (accept more failures)

### Circuit Threshold (5)

**Purpose:** Consecutive failures before circuit breaker opens.

**Rationale:**
- 5 consecutive failures strongly indicates a real problem
- Low enough to detect failures quickly (5 × 3 retries = 15 failed attempts max)
- High enough to tolerate occasional transient errors
- Counts retry-exhausted requests as single failures (not individual retries)

**Tuning:**
- Increase for noisy environments with frequent transient errors
- Decrease for critical paths where fast failure is essential

### Circuit Timeout (30s)

**Purpose:** How long the circuit breaker stays open before attempting recovery.

**Rationale:**
- 30s allows most database issues to resolve (connection issues, brief outages)
- Short enough that users don't wait too long for recovery
- Long enough that repeated probes don't overwhelm a recovering database
- After 30s, circuit enters half-open state: allows one request through

**Tuning:**
- Increase if database recovery typically takes longer
- Decrease for faster recovery at the cost of more probe requests

### Rate Limit RPS (2000)

**Purpose:** Maximum requests per second per client IP.

**Rationale:**
- 2000 RPS is generous for legitimate API usage patterns
- Prevents individual clients from overwhelming the server
- Works with burst to allow temporary spikes

**Tuning:**
- Decrease for shared infrastructure or limited database capacity
- Increase for internal services with higher throughput needs

### Rate Limit Burst (100)

**Purpose:** Maximum tokens in the rate limiter bucket (allows temporary burst above RPS).

**Rationale:**
- 100 allows brief traffic spikes (page loads, batch client requests)
- Refills at RateLimitRPS rate (2000/s)
- Large enough to absorb normal traffic patterns

**Tuning:**
- Increase for bursty workloads (batch API clients)
- Decrease to enforce stricter per-client fairness

## Timeout Budget Validation

The configuration validates that retries fit within the request timeout:

```
QueryTimeout * (MaxRetries + 1) <= RequestTimeout
```

This ensures:
1. All retry attempts can complete before the HTTP request times out
2. Clients receive a proper response instead of a connection timeout
3. Resources aren't held longer than necessary

With defaults:
```
5s * (3 + 1) = 20s <= 25s (RequestTimeout) ✓
```

This leaves 5s of buffer for request processing overhead.

## Retryable Errors

The retry policy handles these transient errors:

| Error Type | Examples |
|------------|----------|
| Network | Timeout, connection reset, broken pipe |
| PostgreSQL Connection | Class 08xxx (connection exception) |
| PostgreSQL Locking | 40001 (serialization), 40P01 (deadlock), 55P03 (lock_not_available) |
| PostgreSQL Admin | Class 57P0x (operator intervention, shutdown, recovery) |
| Context | DeadlineExceeded (not Canceled) |

**Not retried:**
- Query syntax errors (Class 42xxx)
- Constraint violations (Class 23xxx)
- Invalid data (Class 22xxx)
- Client cancellation (context.Canceled)

## Production Recommendations

### High-Availability Setup
```bash
export QUERY_TIMEOUT=3s
export MAX_RETRIES=5
export CIRCUIT_THRESHOLD=3
export CIRCUIT_TIMEOUT=60s
```
- More retries with shorter timeout
- Faster circuit breaker opening
- Longer recovery period

### Low-Latency Setup
```bash
export QUERY_TIMEOUT=2s
export MAX_RETRIES=1
export CIRCUIT_THRESHOLD=10
export CIRCUIT_TIMEOUT=15s
```
- Fewer retries for faster failure
- Higher threshold tolerates more errors
- Faster recovery attempts

### High-Throughput Setup
```bash
export RATE_LIMIT_RPS=5000
export RATE_LIMIT_BURST=500
export CIRCUIT_THRESHOLD=10
```
- Higher rate limits
- More tolerant circuit breaker
- Good for internal microservices

## Monitoring

Key metrics to monitor for tuning:

1. **Retry rate**: High rate may indicate database issues or aggressive timeouts
2. **Circuit breaker state changes**: Frequent changes indicate instability
3. **p99 latency**: Retries add latency; watch for SLA breaches
4. **Rate limit rejections**: May indicate need to increase limits or client issues

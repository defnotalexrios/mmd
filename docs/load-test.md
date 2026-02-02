# Load Testing Guide

This document describes how to run load tests and interpret results for the Memed API.

## Prerequisites

- [k6](https://k6.io/docs/get-started/installation/) installed
- API server running (`mise run run`)
- Database seeded with test data (`mise run import`)

## Running Load Tests

```bash
k6 run k6/k6-load-test.js
```

## Test Scenarios

The load test includes three sequential scenarios:

| Scenario | Duration | Virtual Users | Purpose |
|----------|----------|---------------|---------|
| Smoke | 10s | 1 | Verify system works |
| Load | 60s | 0→50→0 | Normal expected traffic |
| Stress | 70s | 0→100→200→0 | Find system limits |

### Smoke Test (0-10s)
Single user verifies basic functionality before ramping up.

### Load Test (15-75s)
Simulates normal production traffic:
- Ramps to 50 concurrent users over 20s
- Sustains 50 users for 30s
- Ramps down over 10s

### Stress Test (80-150s)
Pushes system limits:
- Ramps to 100 users over 10s
- Sustains 100 users for 20s
- Ramps to 200 users over 10s
- Sustains 200 users for 20s
- Ramps down over 10s

## Performance Thresholds

The test fails if these thresholds are not met:

| Metric | Threshold | Rationale |
|--------|-----------|-----------|
| p95 latency | < 500ms | 95% of requests must complete in under 500ms |
| p99 latency | < 1000ms | 99% of requests must complete in under 1s |
| Error rate | < 1% | Less than 1% of requests can fail |

## Baseline Performance

Expected baseline on a typical development machine (Intel i9, PostgreSQL local):

| Metric | Expected Value |
|--------|----------------|
| Avg latency | < 50ms |
| p95 latency | < 100ms |
| p99 latency | < 200ms |
| Throughput | > 500 req/s |
| Error rate | 0% |

**Note:** Production performance depends on:
- Database connection pool size
- Network latency to PostgreSQL
- Available CPU cores
- Memory for connection caching

## Custom Metrics

The test tracks two custom metrics:

### `errors` (Rate)
Percentage of requests that failed any check. Target: < 1%

### `pagination_latency` (Trend)
Measures latency specifically for cursor-based pagination requests.
This validates the O(1) pagination claim—latency should remain constant
regardless of cursor position.

## Test Coverage

Each iteration tests:

1. **First page request** - `GET /users/{id}/segmentations?limit=100`
   - Validates HTTP 200 status
   - Validates user_id in response
   - Checks response time < 200ms

2. **Pagination request** (if next_cursor exists)
   - Validates HTTP 200 status
   - Validates response contains segmentation data

## Interpreting Results

### Healthy Results
```
p95 latency: < 100ms
p99 latency: < 200ms
Error rate: 0%
Throughput: > 500 req/s
```

### Warning Signs
- p95 latency > 200ms: Database may need index optimization
- p99 latency > 500ms: Connection pool may be saturated
- Error rate > 0.1%: Check for rate limiting or connection issues
- Throughput < 200 req/s: Check server CPU and database connections

### Failure Indicators
- p95 latency > 500ms: SLA breach, investigate immediately
- Error rate > 1%: System degraded, check logs
- Pagination latency increases with depth: Index not being used

## Running Specific Scenarios

Run only the smoke test:
```bash
k6 run --env SCENARIO=smoke k6/k6-load-test.js
```

Run with higher load:
```bash
k6 run --vus 100 --duration 60s k6/k6-load-test.js
```

## CI Integration

For CI/CD pipelines, use threshold exit codes:
```bash
k6 run --out json=results.json k6/k6-load-test.js
```

The command exits with code 99 if thresholds fail.

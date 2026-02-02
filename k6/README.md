# K6 Load Testing & Demos

This directory contains [k6](https://k6.io) scripts for load testing and demonstrating API features.

## Quick Start (One Command)

### Option 1: Just Run Tests (Recommended)

```bash
# Everything in one command: unit tests + smoke test + OATS
mise run verify:all

# Or step by step:
mise run verify:load      # Quick smoke test (requires data)
mise run verify:oats      # Observability tests (auto stops/starts API)
```

### Option 2: Full Load Testing

```bash
# Complete workflow: seed data + run all k6 tests
mise run verify:load:full

# Individual components:
mise run seed:1m          # Import 1M rows (~7s)
mise run k6:all           # Run all k6 tests
mise run grafana:k6       # View dashboard
```

### Option 3: CI/CD Pipeline

```bash
# Fast CI workflow: lint + unit tests + smoke (no OATS)
mise run verify:ci
```

## Prerequisites

- [mise](https://mise.jdx.dev/) installed (manages k6 and other tools)
- Docker services running: `docker compose up -d`
- API available at `http://localhost:8080`
- Custom k6 binary built (for InfluxDB streaming): `mise run k6:build`

## Test Scripts

### 1. Load Test (`k6-load-test.js`)

Main load test with smoke, load, and stress scenarios.

```bash
# Quick smoke test (10s)
mise run k6:quick

# Full load test with InfluxDB streaming
mise run k6:load

# Local test (no InfluxDB)
mise run k6:load:local
```

**Scenarios:**
- **Smoke**: 1 VU for 10s (verify system works)
- **Load**: Ramp to 20 VUs for 30s (sustainable load)
- **Stress**: Ramp to 100 VUs (verify graceful degradation)

### 2. Cache Demo (`cache-demo.js`)

Demonstrates Redis cache performance improvement.

```bash
mise run k6:cache
```

**What it shows:**
- Cache miss latency (~5ms - database query)
- Cache hit latency (~0.7ms - Redis read)
- Speedup ratio (~5-7x faster)

### 3. Feature Flag Demo (`feature-flag-demo.js`)

Demonstrates Flipt v2 feature flag functionality.

```bash
mise run k6:feature-flag
```

### 4. Deep Pagination Test (`deep-pagination-test.js`)

Tests cursor-based pagination performance at depth.

```bash
mise run k6:deep-pagination
```

### 5. Resilience Test (`resilience-test.js`)

Validates circuit breaker and rate limiter functionality.

```bash
mise run k6:resilience
```

### 6. OATS Validation (`oats-validation.js`)

Lightweight test to generate telemetry data.

```bash
k6 run k6/oats-validation.js
```

### 7. Throughput Test (`throughput-test.js`)

Maximum throughput benchmark without think time (sleep). Use for capacity planning and performance benchmarking.

```bash
# Default: 100 VUs, 30s duration
mise run k6:throughput

# Custom configuration
MAX_USER_ID=50000 VUS=50 DURATION=60s mise run k6:throughput
```

**Key differences from load test:**
- No sleep between requests (maximum request rate)
- Single scenario (constant VUs)
- Simplified checks (status + stability only)
- Designed for raw throughput measurement

**Rate Limiting:**

The API has a default rate limit of **2000 RPS per IP**. During throughput testing from localhost, you may see high 429 error rates. This is expected behavior.

To test true throughput without rate limiting:

```bash
# Stop current API, then restart with high rate limit
RATE_LIMIT_RPS=100000 mise run run

# In another terminal
MAX_USER_ID=50000 mise run k6:throughput
```

**Typical results (without rate limiting):**

| Metric | Value |
|--------|-------|
| Throughput | 40,000+ req/s |
| Avg latency | ~0.5ms |
| P95 latency | ~1ms |
| 5xx errors | 0 |

## Environment Variables

All scripts support these environment variables:

| Variable | Default | Description |
|----------|---------|-------------|
| `API_URL` | `http://localhost:8080` | API base URL |
| `FLIPT_URL` | `http://localhost:8081` | Flipt URL |
| `MIN_USER_ID` | `1` | Minimum user ID for test data |
| `MAX_USER_ID` | Auto-detected | Maximum user ID (from `SEED_SIZE`) |
| `SEED_SIZE` | `manual` | Data size: `1m`, `10m`, or `manual` |
| `K6_REPORTS_DIR` | `reports/k6` | Report output directory |
| `VUS` | `100` | Virtual users (throughput test only) |
| `DURATION` | `30s` | Test duration (throughput test only) |

### Examples

```bash
# Run against staging
API_URL=https://api.staging.example.com mise run k6:load

# Custom data range
MIN_USER_ID=1000 MAX_USER_ID=50000 mise run k6:load
```

## Mise Tasks Reference

### Complete Workflows

| Task | Description | Duration |
|------|-------------|----------|
| `mise run verify:all` | Full test suite: unit + smoke + OATS | ~3-5 min |
| `mise run verify:ci` | CI workflow: lint + unit + smoke | ~2 min |
| `mise run verify:load` | Quick smoke test (requires data) | ~15s |
| `mise run verify:load:full` | Seed 1M + all k6 tests | ~2 min |
| `mise run verify:oats` | OATS (auto stops/starts API) | ~2 min |

### Individual Tests

| Task | Description |
|------|-------------|
| `mise run k6:quick` | 10s smoke test |
| `mise run k6:load` | Full load test (smoke + load + stress) |
| `mise run k6:cache` | Cache performance demo |
| `mise run k6:feature-flag` | Feature flag demo |
| `mise run k6:deep-pagination` | Deep pagination test |
| `mise run k6:resilience` | Resilience test |
| `mise run k6:throughput` | Max throughput benchmark (no sleep) |
| `mise run k6:all` | Run all k6 tests |
| `mise run k6:alerts` | Alert trigger test |

### Data & Reports

| Task | Description |
|------|-------------|
| `mise run seed:1m` | Reset DB + import 1M rows |
| `mise run seed:10m` | Reset DB + import 10M rows |
| `mise run k6:report:open` | Open latest HTML report |
| `mise run k6:report:clean` | Clean reports directory |
| `mise run grafana:k6` | Open k6 dashboard |

## Verification Workflows

```bash
# Full verification with 1M rows
mise run k6:verify:1m

# Full verification with 10M rows
mise run k6:verify:10m

# Both 1M and 10M
mise run k6:verify:all
```

## Interpreting Results

### Load Test

| Metric | Good | Warning | Bad |
|--------|------|---------|-----|
| 5xx errors | 0 | 0 | >0 (UNSTABLE) |
| Error rate (load) | <1% | 1-5% | >5% |
| P95 latency (load) | <200ms | 200-500ms | >500ms |
| P99 latency | <500ms | 500-1000ms | >1000ms |

### SLA vs Test Thresholds

| Metric | SLA | Load Test | Rationale |
|--------|-----|-----------|-----------|
| P95 Latency | <500ms | <200ms | 2.5x stricter for early regression detection |
| P99 Latency | <1000ms | <500ms | 2x stricter for early regression detection |
| Error Rate | <1% | <1% | Aligned with SLA |
| 5xx Errors | N/A | 0 | Stability is non-negotiable |

## Reports

All tests generate HTML reports saved to `reports/k6/{seed_size}/`:

```bash
# View latest report
mise run k6:report:open

# List all reports
ls -la reports/k6/
```

## Architecture

```
┌─────────────┐      ┌──────────────┐      ┌─────────────┐
│   k6 Test   │──────▶│   API (Go)   │──────▶│   Flipt     │
│   Scripts   │      │              │      │   (Flags)   │
└─────────────┘      │  ┌────────┐  │      └─────────────┘
                     │  │ Cache  │  │
                     │  │ Layer  │  │      ┌─────────────┐
                     │  └───┬────┘  │──────▶│   Redis     │
                     │      │       │      │   (Cache)   │
                     │  ┌───┴───┐   │      └─────────────┘
                     │  │  DB   │   │
                     │  │(PgSQL)│   │
                     │  └───────┘   │
                     └──────────────┘
```

## Troubleshooting

### Port 8080 in use
```bash
# OATS needs port 8080. The task will auto-stop your API,
# but if it fails:
fuser -k 8080/tcp
```

### No test data
```bash
# Load tests need data
mise run seed:1m   # Quick: 1M rows (~7s)
mise run seed:10m  # Full: 10M rows (~60s)
```

### Missing k6 binary
```bash
# Build custom k6 with InfluxDB support
mise run k6:build
```

### Reports not generating
```bash
# Ensure reports directory exists
mkdir -p reports/k6
```

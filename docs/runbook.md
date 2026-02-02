# Production Runbook

Operational procedures for the Memed API service.

## Service Overview

- **Service**: User Segmentation Query API
- **Port**: 8080 (default)
- **Health Endpoint**: `/health/ready`
- **Dependencies**: PostgreSQL 16

## Health Checks

### Liveness Probe
```
GET /health/live
```
Returns 200 if the process is running. Use for Kubernetes livenessProbe.

### Readiness Probe
```
GET /health/ready
```
Returns 200 if:
- Database connection pool is healthy
- Circuit breaker is closed

Use for Kubernetes readinessProbe and load balancer health checks.

### Legacy Health
```
GET /health
```
Same as readiness check. For backwards compatibility.

## Startup Procedure

1. Verify PostgreSQL is accessible
2. Start the service:
   ```bash
   DATABASE_URL=postgres://... ./bin/api
   ```
3. Wait for log message: `starting server addr=0.0.0.0:8080`
4. Verify health: `curl http://localhost:8080/health/ready`

## Shutdown Procedure

The service handles SIGTERM and SIGINT gracefully:

1. Send signal: `kill -TERM <pid>`
2. Service logs: `shutting down server`
3. New connections are rejected immediately
4. In-flight requests have 10 seconds to complete
5. Database pool connections are closed
6. OpenTelemetry flushes traces (5 second timeout)

**Warning**: Do not use `kill -9` (SIGKILL) unless necessary. This prevents graceful cleanup.

## Common Issues

### Panic Recovery

The service includes automatic panic recovery middleware. When a handler panics:

1. The panic is caught and logged with full stack trace
2. The request returns HTTP 500 Internal Server Error
3. Other requests continue processing normally
4. The service does NOT restart

**Symptoms:**
- Log entry: `panic recovered` with stack trace
- Sporadic 500 errors for specific requests

**Diagnosis:**
1. Search logs for `panic recovered`
2. Review the stack trace to identify the faulty code path
3. Check recent deployments for changes in that code area

**Resolution:**
1. Fix the bug in the code that caused the panic
2. Deploy the fix
3. No immediate action needed - service continues running

### High Latency

**Symptoms:**
- p95 latency > 200ms
- Increased response times in monitoring

**Diagnosis:**
1. Check database query performance:
   ```sql
   SELECT query, calls, mean_time, max_time
   FROM pg_stat_statements
   ORDER BY mean_time DESC LIMIT 10;
   ```
2. Check connection pool saturation:
   - Monitor `db_pool_acquired_conns` metric
   - If approaching `DB_MAX_CONNS`, increase pool size
3. Check for missing indexes:
   ```sql
   EXPLAIN ANALYZE
   SELECT * FROM segmentations
   WHERE user_id = 12345 AND id > '...'
   ORDER BY id LIMIT 100;
   ```

**Resolution:**
- Scale database vertically (more CPU/RAM)
- Increase `DB_MAX_CONNS` if pool is saturated
- Verify covering index exists (see docs/schema.md)

### Circuit Breaker Open

**Symptoms:**
- Logs show: `circuit breaker state changed from=closed to=open`
- `/health/ready` returns 503
- Requests fail with circuit breaker errors

**Diagnosis:**
1. Check database connectivity:
   ```bash
   psql $DATABASE_URL -c "SELECT 1"
   ```
2. Check recent error logs for root cause
3. Check database status:
   ```sql
   SELECT state, count(*) FROM pg_stat_activity GROUP BY state;
   ```

**Resolution:**
1. Fix underlying database issue
2. Wait for circuit timeout (default 30s)
3. Circuit will half-open and allow test requests
4. If test succeeds, circuit closes automatically

**Emergency Override:**
If you need to reset the circuit immediately, restart the service. This is safe due to graceful shutdown.

### Rate Limiting

**Symptoms:**
- Clients receive 429 Too Many Requests
- Logs show rate limit exceeded

**Diagnosis:**
1. Identify affected client IPs from logs
2. Check if legitimate traffic or abuse
3. Review `RATE_LIMIT_RPS` and `RATE_LIMIT_BURST` settings

**Resolution:**
- For legitimate high-traffic clients: increase rate limits
- For abuse: block at load balancer/firewall
- For misconfigured clients: contact client owners

### Database Connection Exhausted

**Symptoms:**
- New requests fail with connection errors
- `db_pool_acquired_conns` equals `DB_MAX_CONNS`

**Diagnosis:**
1. Check for long-running transactions:
   ```sql
   SELECT pid, now() - xact_start as duration, query
   FROM pg_stat_activity
   WHERE state != 'idle'
   ORDER BY duration DESC;
   ```
2. Check for connection leaks in application logs

**Resolution:**
1. Terminate long-running queries if safe:
   ```sql
   SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE ...;
   ```
2. Increase `DB_MAX_CONNS` (may require database restart)
3. Check for application bugs causing connection leaks

### Out of Memory

**Symptoms:**
- Service killed by OOM killer
- Dmesg shows: `Out of memory: Killed process`

**Diagnosis:**
1. Check memory limits in container/cgroup
2. Review recent traffic patterns for spikes
3. Check for memory leaks with profiling

**Resolution:**
1. Increase memory limits
2. Review `DB_MAX_CONNS` (each connection uses memory)
3. Check `PAGINATION_MAX_LIMIT` (large pages use more memory)

## Metrics

Key metrics to monitor:

| Metric | Description | Alert Threshold |
|--------|-------------|-----------------|
| `http_request_duration_seconds` | Request latency | p95 > 500ms |
| `http_requests_total` | Request count by status | 5xx rate > 1% |
| `db_pool_acquired_conns` | Active DB connections | > 80% of max |
| `db_circuit_breaker_open` | Circuit breaker state | = 1 |
| `go_goroutines` | Active goroutines | > 10000 |
| `go_memstats_heap_alloc_bytes` | Heap memory | > 80% of limit |

## Scaling

### Horizontal Scaling

The service is stateless and can be scaled horizontally:

1. Deploy multiple instances behind a load balancer
2. Use health checks for load balancer: `/health/ready`
3. Each instance needs its own database connection pool

**Considerations:**
- Total connections = instances × `DB_MAX_CONNS`
- PostgreSQL has a `max_connections` limit
- Consider connection pooler (PgBouncer) for many instances

### Vertical Scaling

Increase resources for single instance:

| Resource | Impact |
|----------|--------|
| CPU | More concurrent request processing |
| Memory | Larger connection pools, more cached data |
| Database CPU | Faster query execution |
| Database Memory | Better caching, less disk I/O |

## Disaster Recovery

### Database Failure

1. Circuit breaker will open automatically
2. `/health/ready` will fail, removing from load balancer
3. Fix database issue
4. Circuit will recover automatically after timeout

### Service Crash

1. Container orchestrator restarts service
2. New instance starts fresh (no state to recover)
3. Existing requests on other instances continue

### Data Corruption

1. Stop the importer to prevent further writes
2. Identify affected data range
3. Restore from backup or re-import affected segments
4. Verify data integrity:
   ```sql
   SELECT COUNT(*) FROM segmentations WHERE data IS NULL;
   SELECT COUNT(*) FROM segmentations WHERE NOT json_valid(data);
   ```

## Maintenance

### Deploying New Version

1. Build new binary: `mise run build`
2. Deploy to staging, verify health
3. Rolling deployment in production:
   - Start new instance
   - Wait for health check to pass
   - Stop old instance (graceful shutdown)
4. Monitor error rates and latency

### Database Migrations

1. **Always backup first**
2. Apply migrations during low-traffic period
3. Migrations that add indexes may lock tables briefly
4. Test migrations on staging with production-like data volume

### Re-importing Data

```bash
# Stop existing import if running
# Clear existing data (optional)
psql $DATABASE_URL -c "TRUNCATE segmentations;"

# Run import
mise run import
```

Import is atomic: if it fails, no partial data is written.

# ADR 013: PostgreSQL Production Tuning

## Status
Accepted

## Context

PostgreSQL default configuration is intentionally conservative, optimized for compatibility rather than performance. For a high-performance segmentation query system handling millions of rows, specific tuning is required.

Key challenges:
- Default memory settings assume minimal resources.
- Storage cost estimates assume spinning disks (HDD), not SSDs.
- Autovacuum defaults are too conservative for tables with millions of rows.
- Connection overhead can exhaust memory under high concurrency.

## Decision

Tune PostgreSQL for a production environment with SSD storage and sufficient RAM. The recommendations below assume a 16GB RAM system with NVMe SSD.

### Memory Configuration

| Parameter | Recommendation | Rationale |
|-----------|---------------|-----------|
| `shared_buffers` | 25% of RAM, max 8GB | Main memory cache. Monitor `pg_stat_bgwriter.buffers_backend` (high values = increase this) |
| `effective_cache_size` | 50-75% of RAM | Hint to planner about total cache. Doesn't allocate memory. Too low = planner avoids efficient index scans |
| `work_mem` | RAM / max_connections / 4 | Per-operation memory. **DANGER**: 100 connections × 64MB × 4 operations = 25GB! Start low, increase if `EXPLAIN` shows "Sort Method: external merge Disk" |
| `maintenance_work_mem` | 256MB - 2GB | For VACUUM, CREATE INDEX. Safe to set higher than `work_mem` (one vacuum per table) |

Example for 16GB RAM, 200 connections:
```
shared_buffers = 4GB
effective_cache_size = 12GB
work_mem = 32MB
maintenance_work_mem = 512MB
```

### SSD/Storage Optimizations

| Parameter | HDD | SSD | NVMe |
|-----------|-----|-----|------|
| `random_page_cost` | 4.0 (default) | 1.1-1.5 | 1.0-1.1 |
| `effective_io_concurrency` | 1-2 | 200 | 200 × drives |

Wrong `random_page_cost` causes the planner to avoid index scans. `effective_io_concurrency` enables prefetching during bitmap heap scans.

### WAL and Checkpoint Tuning

| Parameter | Value | Rationale |
|-----------|-------|-----------|
| `wal_buffers` | 64MB | Buffer for WAL before disk write. Reduces WAL write contention |
| `max_wal_size` | 2-8GB | WAL size before checkpoint. Larger = fewer checkpoints = better write performance. **Tradeoff**: longer crash recovery |
| `checkpoint_completion_target` | 0.9 | Spread checkpoint I/O over 90% of interval to reduce I/O spikes |

### Query Execution

| Parameter | OLTP | OLAP |
|-----------|------|------|
| `jit` | off | on |

JIT compilation adds overhead for simple queries. Only beneficial for complex analytics with long-running queries.

### Autovacuum (Critical for OLTP)

Default autovacuum is too lazy for large tables:

| Parameter | Default | Production | Rationale |
|-----------|---------|------------|-----------|
| `autovacuum_vacuum_scale_factor` | 0.2 | 0.01-0.02 | Default waits for 20% dead tuples. 10M rows × 0.2 = 2M dead tuples before vacuum! |
| `autovacuum_analyze_scale_factor` | 0.1 | 0.005 | Updates statistics for query planner. Set to half of vacuum_scale_factor |
| `autovacuum_vacuum_cost_delay` | 2ms | 0 | Throttles vacuum I/O. SSD: no throttling needed. Increase if vacuum impacts latency |
| `autovacuum_max_workers` | 3 | 3-6 | Concurrent vacuum workers. Increase based on table count |

### Connection Management

Each connection uses ~5-10MB for `work_mem` operations. For high connection counts:

- **< 100 connections**: Direct PostgreSQL connections acceptable.
- **> 100 connections**: Use PgBouncer in transaction pooling mode.

PgBouncer configuration:
```
POOL_MODE: transaction
MAX_CLIENT_CONN: 1000
DEFAULT_POOL_SIZE: 25
```

### Logging for Production Debugging

```
log_min_duration_statement = 1000   # Log queries > 1 second
log_checkpoints = on                # Log checkpoint activity
log_autovacuum_min_duration = 0     # Log all autovacuum activity
```

### Container Configuration

When running in Docker, set `shm_size` to at least 2× `maintenance_work_mem`:

```yaml
shm_size: 1gb
```

Symptom of too small: "could not resize shared memory segment" errors.

## Consequences

### Positive

- **Query performance**: Proper memory and storage settings enable efficient query plans.
- **Table health**: Aggressive autovacuum prevents table bloat and maintains statistics.
- **Predictable latency**: Checkpoint tuning reduces I/O spikes.
- **Scalability**: Connection pooling enables high concurrency without memory exhaustion.

### Negative

- More memory committed to PostgreSQL.
- Longer crash recovery with larger `max_wal_size`.
- Requires monitoring to validate settings match workload.
- Settings must be adjusted when hardware changes.

## Monitoring

Key metrics to validate tuning:

| Metric | Source | Action |
|--------|--------|--------|
| Cache hit ratio | `pg_stat_database` | Should be > 99%. Low = increase `shared_buffers` |
| Buffers backend | `pg_stat_bgwriter` | High = increase `shared_buffers` |
| Disk sorts | `EXPLAIN ANALYZE` | "external merge Disk" = increase `work_mem` |
| Dead tuples | `pg_stat_user_tables` | Accumulating = tune autovacuum |
| Checkpoint frequency | Logs | Too frequent = increase `max_wal_size` |

## References

- [PostgreSQL Wiki: Tuning Your PostgreSQL Server](https://wiki.postgresql.org/wiki/Tuning_Your_PostgreSQL_Server)
- [PGTune](https://pgtune.leopard.in.ua/) - Configuration calculator
- [PostgreSQL Documentation: Resource Consumption](https://www.postgresql.org/docs/current/runtime-config-resource.html)
- [Cybertec: Autovacuum Tuning Basics](https://www.cybertec-postgresql.com/en/postgresql-autovacuum-tuning-basics/)

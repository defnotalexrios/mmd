# PostgreSQL Production Tuning Guide

This document describes the PostgreSQL optimizations applied to the memed segmentations service, with guidance for production deployment.

## Table of Contents

1. [Hardware Assumptions](#hardware-assumptions)
2. [Memory Configuration](#memory-configuration)
3. [SSD/Storage Optimizations](#ssdstorage-optimizations)
4. [WAL and Checkpoint Tuning](#wal-and-checkpoint-tuning)
5. [Query Execution Settings](#query-execution-settings)
6. [Autovacuum Configuration](#autovacuum-configuration)
7. [Schema Optimizations](#schema-optimizations)
8. [Maintenance Operations](#maintenance-operations)
9. [Monitoring Recommendations](#monitoring-recommendations)
10. [Scaling Considerations](#scaling-considerations)

---

## Hardware Assumptions

The configurations below assume:

| Resource | Development | Production (Small) | Production (Large) |
|----------|-------------|-------------------|-------------------|
| RAM | 4GB | 16GB | 64GB+ |
| CPU | 4 cores | 8 cores | 32+ cores |
| Storage | SSD | NVMe SSD | NVMe SSD (RAID) |
| Connections | 25 | 100-200 | 500+ (with PgBouncer) |

**Scale the values proportionally based on your actual hardware.**

---

## Memory Configuration

### shared_buffers

```sql
-- Development: 512MB
-- Production: 25% of total RAM, max 8GB on Linux (due to diminishing returns)
shared_buffers = '4GB'  -- For 16GB RAM system
```

**Why**: PostgreSQL's main memory cache for table and index data. Too small = excessive disk I/O. Too large = diminishing returns and OS cache competition.

**Production guidance**:
- 16GB RAM → 4GB shared_buffers
- 64GB RAM → 8GB shared_buffers (cap here)
- Monitor `pg_stat_bgwriter.buffers_backend` - high values indicate shared_buffers too small

### effective_cache_size

```sql
-- Hint to query planner about total available cache (shared_buffers + OS cache)
-- Production: 50-75% of total RAM
effective_cache_size = '12GB'  -- For 16GB RAM system
```

**Why**: Doesn't allocate memory - just tells the planner how much cache to expect. Affects join and index scan decisions.

**Production guidance**:
- Set to RAM minus what other processes need
- Too low = planner avoids efficient index scans
- Too high = no harm, but inaccurate estimates

### work_mem

```sql
-- Per-operation memory for sorts, hashes, and joins
-- Production: Total RAM / max_connections / 4
work_mem = '16MB'  -- Conservative for many connections
```

**Why**: Each query operation (sort, hash join) can use this much memory. With 100 connections doing complex queries, memory can spike to 100 × work_mem × operations_per_query.

**Production guidance**:
- Start conservative: 16-32MB
- Monitor `EXPLAIN (ANALYZE, BUFFERS)` for "Sort Method: external merge Disk"
- Increase for analytics workloads, decrease for high-concurrency OLTP
- **DANGER**: Setting too high with many connections causes OOM

### maintenance_work_mem

```sql
-- Memory for VACUUM, CREATE INDEX, ALTER TABLE
-- Production: 256MB - 2GB depending on table sizes
maintenance_work_mem = '512MB'
```

**Why**: Speeds up maintenance operations. Only one VACUUM runs per table, so safe to set higher than work_mem.

**Production guidance**:
- 256MB minimum for tables with millions of rows
- 1-2GB for very large tables (100M+ rows)
- Can set per-session for large index builds: `SET maintenance_work_mem = '2GB';`

---

## SSD/Storage Optimizations

### random_page_cost

```sql
-- Cost ratio of random I/O vs sequential I/O
-- HDD: 4.0 (default) - random is 4x slower
-- SSD: 1.1-1.5 - random is nearly as fast as sequential
-- NVMe: 1.0-1.1
random_page_cost = 1.1
```

**Why**: Default assumes spinning disks. SSDs have near-identical random/sequential performance. Wrong value causes planner to avoid index scans.

**Production guidance**:
- NVMe SSD: 1.0-1.1
- SATA SSD: 1.1-1.5
- Spinning disk: 4.0 (default)
- **Test with EXPLAIN ANALYZE** to verify index scans are chosen appropriately

### effective_io_concurrency

```sql
-- Number of concurrent I/O operations the disk can handle
-- HDD: 1-2
-- SSD: 200
-- NVMe: 200-500
effective_io_concurrency = 200
```

**Why**: Enables prefetching during bitmap heap scans. SSDs can handle hundreds of concurrent requests.

**Production guidance**:
- Single SSD: 200
- RAID array: 200 × number_of_drives
- NVMe: 200-500 (test for your specific drive)

---

## WAL and Checkpoint Tuning

### wal_buffers

```sql
-- Buffer for WAL records before writing to disk
-- Production: 16-64MB
wal_buffers = '64MB'
```

**Why**: Default (often 16MB based on shared_buffers) may be insufficient for write-heavy workloads. Reduces WAL write contention.

**Production guidance**:
- 64MB is generally optimal for most workloads
- Diminishing returns beyond 64MB
- Monitor `pg_stat_wal` for WAL write patterns

### max_wal_size

```sql
-- Maximum WAL size before triggering checkpoint
-- Production: 2GB - 8GB
max_wal_size = '4GB'
```

**Why**: Larger = fewer checkpoints = better write performance. Tradeoff is longer crash recovery time.

**Production guidance**:
- 2GB minimum for write-heavy workloads
- 4-8GB for high-throughput systems
- Monitor checkpoint frequency in logs
- Balance against recovery time requirements (larger = longer recovery)

### checkpoint_completion_target

```sql
-- Spread checkpoint I/O over this fraction of checkpoint interval
-- Production: 0.9 (default in PG14+)
checkpoint_completion_target = 0.9
```

**Why**: Value of 0.9 means spread writes over 90% of time between checkpoints, reducing I/O spikes.

**Production guidance**:
- 0.9 is optimal for most cases
- Lower values (0.5) for systems that need faster crash recovery
- Higher values reduce I/O spikes but extend recovery time

---

## Query Execution Settings

### JIT (Just-In-Time Compilation)

```sql
-- JIT compilation for complex queries
-- OLTP (simple queries): OFF
-- OLAP (complex analytics): ON
jit = off
```

**Why**: JIT adds compilation overhead. Benefits only queries with expensive expressions running long enough to amortize compilation cost.

**Production guidance**:
- **OLTP workloads**: Disable (`jit = off`) - compilation overhead exceeds benefits
- **OLAP/Analytics**: Enable with tuned thresholds
- **Mixed workloads**: Leave on but raise thresholds:
  ```sql
  jit_above_cost = 500000        -- Default: 100000
  jit_inline_above_cost = 1000000 -- Default: 500000
  ```

### Parallel Query

```sql
-- Parallel workers for large sequential scans
max_parallel_workers_per_gather = 2  -- Default, good for OLTP
min_parallel_table_scan_size = '8MB'
```

**Why**: Our queries use LIMIT and index scans - parallelism adds overhead without benefit.

**Production guidance**:
- OLTP with indexes: defaults are fine (parallelism rarely triggered)
- Analytics on large tables: increase `max_parallel_workers_per_gather` to CPU_cores / 2
- Disable for connection-heavy OLTP: `max_parallel_workers_per_gather = 0`

---

## Autovacuum Configuration

### Scale Factors

```sql
-- Trigger vacuum after this fraction of table is modified
-- Default: 0.2 (20%) - too lazy for large tables

-- Production settings for 10M+ row tables:
autovacuum_vacuum_scale_factor = 0.02   -- Vacuum after 2% changes (200K rows)
autovacuum_analyze_scale_factor = 0.01  -- Analyze after 1% changes (100K rows)
```

**Why**: Default 20% means a 10M row table waits for 2M changes before vacuum. Dead tuples accumulate, bloating tables and slowing queries.

**Production guidance**:
- Large tables (10M+): 0.01-0.02
- Very large tables (100M+): Consider fixed thresholds per-table:
  ```sql
  ALTER TABLE segmentations SET (
    autovacuum_vacuum_threshold = 50000,
    autovacuum_vacuum_scale_factor = 0
  );
  ```

### Cost Delay

```sql
-- Delay between vacuum I/O operations (throttling)
-- Default: 2ms - very conservative
-- Production with SSD: 0 (no throttling needed)
autovacuum_vacuum_cost_delay = 0
```

**Why**: Default throttles vacuum to reduce I/O impact on queries. SSDs handle concurrent I/O well, so throttling is unnecessary.

**Production guidance**:
- SSD: 0 (no delay)
- HDD or I/O-sensitive workloads: 2-10ms
- Monitor I/O during vacuum; adjust if queries are impacted

### Workers

```sql
-- Number of concurrent autovacuum workers
-- Production: 3-6 depending on table count
autovacuum_max_workers = 4
```

**Production guidance**:
- 3-4 for databases with < 100 tables
- 5-6 for databases with many tables
- Each worker uses up to `autovacuum_work_mem` (or `maintenance_work_mem`)

---

## Schema Optimizations

### Covering Index (Index-Only Scans)

```sql
-- Standard index requires heap access for non-indexed columns
CREATE INDEX idx_old ON segmentations(user_id, id);

-- Covering index includes all needed columns - enables index-only scans
CREATE INDEX idx_segmentations_user_id_covering
ON segmentations(user_id, id)
INCLUDE (segmentation_type, segmentation_name, data);
```

**Why**: Index-only scans read only from the index, avoiding heap (table) access entirely. Dramatically faster for queries that select included columns.

**Production guidance**:
- Use for hot queries where all SELECT columns can be included
- Tradeoff: larger index size (ours grew from 488MB to 1GB)
- Requires regular VACUUM to maintain visibility map
- Verify with `EXPLAIN ANALYZE` - look for "Index Only Scan" and "Heap Fetches: 0"

### TOAST Storage for Small JSONB

```sql
-- Default JSONB storage: extended (compress + out-of-line for large values)
-- For consistently small JSONB (~38 bytes avg): plain storage avoids overhead
ALTER TABLE segmentations ALTER COLUMN data SET STORAGE PLAIN;
```

**Why**: TOAST compression/decompression has CPU overhead. For small values that never exceed 2KB, PLAIN storage is faster.

**Production guidance**:
- Check average size: `SELECT avg(pg_column_size(data)) FROM table LIMIT 10000;`
- < 100 bytes average: consider PLAIN
- Variable sizes with some large values: keep EXTENDED
- **Warning**: PLAIN storage can bloat rows if values grow larger than expected

### UUID v7 Primary Key

```sql
-- UUID v7 is time-ordered (lexicographically sortable)
-- Benefits: natural ordering, no sequence contention, globally unique
id UUID PRIMARY KEY  -- Generated in application with uuid.NewV7()
```

**Production guidance**:
- Ideal for distributed systems (no coordination needed)
- Enables efficient cursor-based pagination
- Slightly larger than BIGINT (16 bytes vs 8 bytes)
- Generate in application, not database (for ordering guarantee)

---

## Maintenance Operations

### CLUSTER (Physical Reordering)

```sql
-- Physically reorder table rows to match index order
-- BEFORE: user_id correlation = -0.002 (random order)
-- AFTER:  user_id correlation = 1.0 (perfect order)
CLUSTER segmentations USING idx_segmentations_user_id_covering;
```

**Why**: Improves cache locality - all rows for a user are stored contiguously on disk.

**Production guidance**:
- **Requires exclusive lock** - schedule during maintenance window
- **Requires 2x table space** temporarily during rewrite
- Run periodically (weekly/monthly) if data becomes fragmented
- Alternative: `pg_repack` extension for online reordering

### VACUUM ANALYZE

```sql
-- Update visibility map (enables index-only scans) and statistics
VACUUM ANALYZE segmentations;
```

**Production guidance**:
- Run after CLUSTER
- Run after bulk imports
- Autovacuum handles routine maintenance
- For emergency bloat: `VACUUM FULL` (exclusive lock, rewrites table)

---

## Monitoring Recommendations

### Essential Queries

```sql
-- Check for missing indexes (sequential scans on large tables)
SELECT schemaname, relname, seq_scan, seq_tup_read,
       idx_scan, idx_tup_fetch
FROM pg_stat_user_tables
WHERE seq_scan > 0
ORDER BY seq_tup_read DESC;

-- Check index usage (find unused indexes to drop)
SELECT indexrelname, idx_scan, pg_size_pretty(pg_relation_size(indexrelid))
FROM pg_stat_user_indexes
WHERE idx_scan = 0 AND indexrelid NOT IN (
    SELECT conindid FROM pg_constraint WHERE contype = 'p'
);

-- Check table bloat
SELECT relname,
       n_dead_tup,
       n_live_tup,
       round(100.0 * n_dead_tup / nullif(n_live_tup + n_dead_tup, 0), 2) as dead_pct
FROM pg_stat_user_tables
WHERE n_dead_tup > 10000
ORDER BY n_dead_tup DESC;

-- Check for long-running queries
SELECT pid, now() - pg_stat_activity.query_start AS duration, query
FROM pg_stat_activity
WHERE state != 'idle' AND now() - pg_stat_activity.query_start > interval '1 minute';
```

### Extensions to Install

```sql
-- Query performance tracking (essential for production)
CREATE EXTENSION pg_stat_statements;

-- View slowest queries
SELECT query, calls, mean_exec_time, total_exec_time
FROM pg_stat_statements
ORDER BY mean_exec_time DESC
LIMIT 20;
```

---

## Scaling Considerations

### When to Add PgBouncer

| Symptom | Threshold | Action |
|---------|-----------|--------|
| Connection count | > 100 concurrent | Add PgBouncer |
| Connection errors | Any "too many connections" | Add PgBouncer |
| Connection latency | > 5ms connect time | Add PgBouncer |

**PgBouncer configuration**:
```ini
[databases]
memed = host=localhost port=5432 dbname=memed

[pgbouncer]
pool_mode = transaction  ; Best for OLTP
max_client_conn = 1000
default_pool_size = 25
```

### When to Add Read Replicas

| Symptom | Threshold | Action |
|---------|-----------|--------|
| Read/write ratio | > 10:1 reads | Add replica |
| CPU on primary | > 70% from reads | Add replica |
| Query latency | Increasing under load | Add replica |

### When to Partition

| Symptom | Threshold | Action |
|---------|-----------|--------|
| Table size | > 100M rows | Consider partitioning |
| VACUUM duration | > 1 hour | Partition for faster maintenance |
| Query patterns | Always filter by range | Partition by that column |

**Partitioning example**:
```sql
-- Range partition by user_id
CREATE TABLE segmentations (
    id UUID,
    user_id INTEGER,
    ...
) PARTITION BY RANGE (user_id);

CREATE TABLE segmentations_0_100k PARTITION OF segmentations
    FOR VALUES FROM (0) TO (100000);
CREATE TABLE segmentations_100k_200k PARTITION OF segmentations
    FOR VALUES FROM (100000) TO (200000);
```

---

## Docker Production Configuration

```yaml
services:
  postgres:
    image: postgres:16-alpine
    shm_size: 1gb  # Required for large maintenance_work_mem
    command:
      - "postgres"
      - "-c"
      - "shared_buffers=4GB"
      # ... other settings
    deploy:
      resources:
        limits:
          memory: 16G
        reservations:
          memory: 8G
```

**Key Docker considerations**:
- `shm_size`: Must be larger than largest expected `maintenance_work_mem` operation
- Memory limits: Set container limit higher than PostgreSQL memory settings
- Storage: Use volume mounts with SSD-backed storage, not overlay filesystem

---

## Quick Reference Card

| Setting | Dev | Prod (16GB) | Prod (64GB) |
|---------|-----|-------------|-------------|
| shared_buffers | 512MB | 4GB | 8GB |
| effective_cache_size | 3GB | 12GB | 48GB |
| work_mem | 16MB | 32MB | 64MB |
| maintenance_work_mem | 256MB | 512MB | 2GB |
| random_page_cost | 1.1 | 1.1 | 1.1 |
| effective_io_concurrency | 200 | 200 | 200 |
| wal_buffers | 16MB | 64MB | 64MB |
| max_wal_size | 2GB | 4GB | 8GB |
| jit | off | off | off* |
| autovacuum_vacuum_scale_factor | 0.02 | 0.01 | 0.005 |

*Enable JIT for analytics workloads

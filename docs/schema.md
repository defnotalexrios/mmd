# Database Schema

## Overview

The segmentation system uses a single PostgreSQL table optimized for high-throughput cursor-based pagination queries.

## Table: `segmentations`

```sql
CREATE TABLE segmentations (
    id                UUID PRIMARY KEY,
    user_id           INTEGER NOT NULL,
    segmentation_type VARCHAR(50) NOT NULL,
    segmentation_name VARCHAR(100) NOT NULL,
    data              JSONB NOT NULL,
    created_at        TIMESTAMP DEFAULT NOW()
);
```

### Column Details

| Column | Type | Description |
|--------|------|-------------|
| `id` | UUID | UUID v7 primary key (time-ordered, generated in application) |
| `user_id` | INTEGER | User identifier - all queries filter by this column |
| `segmentation_type` | VARCHAR(50) | Type: 'specialty', 'drug', or 'patient' |
| `segmentation_name` | VARCHAR(100) | Display name within the segmentation type |
| `data` | JSONB | Arbitrary JSON payload (typically small, ~38 bytes average) |
| `created_at` | TIMESTAMP | Audit timestamp (server default) |

## Indexes

### Covering Index for Pagination

```sql
CREATE INDEX idx_segmentations_user_id_covering
ON segmentations(user_id, id)
INCLUDE (segmentation_type, segmentation_name, data);
```

This covering index is the core optimization enabling efficient pagination:

#### How It Works

1. **Standard Index** (`user_id, id`): PostgreSQL uses the index to find matching rows, then fetches full row data from the heap (table data pages).

2. **Covering Index** with INCLUDE: All queried columns are stored in the index leaf pages. PostgreSQL can satisfy the query entirely from the index, avoiding heap access.

#### Query Pattern

```sql
SELECT id, segmentation_type, segmentation_name, data
FROM segmentations
WHERE user_id = $1 AND id > $2
ORDER BY id
LIMIT $3;
```

With the covering index, this becomes an **Index Only Scan**:

```
Index Only Scan using idx_segmentations_user_id_covering
  Index Cond: ((user_id = 1) AND (id > '...'::uuid))
  Heap Fetches: 0  -- No heap access!
```

#### Performance Impact

- **Standard index**: Index Scan → Heap Fetch → Return
- **Covering index**: Index Only Scan → Return

Measured improvement: **76-89% faster** queries compared to non-covering index.

#### Tradeoffs

- Index size approximately 2x larger (includes all column data)
- Requires periodic VACUUM to maintain visibility map for Index Only Scans
- INSERT/UPDATE slightly slower due to larger index maintenance

## Storage Optimization

### JSONB PLAIN Storage

```sql
ALTER TABLE segmentations ALTER COLUMN data SET STORAGE PLAIN;
```

By default, JSONB uses EXTENDED storage (compress + out-of-line for large values). For consistently small values (< 2KB), PLAIN storage avoids compression overhead.

**When to use PLAIN:**
- Average `data` column size < 500 bytes
- Most values are similar sizes

**Check your data:**
```sql
SELECT avg(pg_column_size(data)) FROM segmentations LIMIT 10000;
```

## UUID v7 Benefits

UUID v7 (RFC 9562) encodes a Unix timestamp in the most significant bits:

```
0192d4e0-7b8a-7000-8000-000000000001
^^^^^^^^ ^^^^
timestamp  |
         random
```

### Benefits for This System

1. **Time-Ordered**: New IDs are lexicographically greater than older IDs
2. **Efficient B-tree**: Inserts append near the "right edge" (minimal page splits)
3. **Cursor Pagination**: `WHERE id > $cursor` performs a direct index seek
4. **No Contention**: Generated in application, no database sequence needed

### Example Cursor Query

```sql
-- First page
SELECT * FROM segmentations WHERE user_id = 1 ORDER BY id LIMIT 100;

-- Next page (using last ID as cursor)
SELECT * FROM segmentations WHERE user_id = 1 AND id > '0192d4e0-...' ORDER BY id LIMIT 100;
```

Both queries have **O(1) performance** - the cursor directly positions the index scan.

## Maintenance

### After Bulk Imports

```sql
-- Update visibility map for Index Only Scans
VACUUM ANALYZE segmentations;
```

### Physical Row Ordering (Optional)

```sql
-- Physically reorder rows by user_id for cache locality
CLUSTER segmentations USING idx_segmentations_user_id_covering;

-- Check correlation (should be ~1.0 after CLUSTER)
SELECT correlation FROM pg_stats
WHERE tablename = 'segmentations' AND attname = 'user_id';
```

**Note:** CLUSTER requires exclusive lock. Schedule during maintenance windows.

## Query Examples

### Get First Page

```sql
SELECT id, segmentation_type, segmentation_name, data
FROM segmentations
WHERE user_id = 12345
ORDER BY id
LIMIT 100;
```

### Get Next Page (Cursor)

```sql
SELECT id, segmentation_type, segmentation_name, data
FROM segmentations
WHERE user_id = 12345 AND id > '0192d4e0-7b8a-7000-8000-000000000100'
ORDER BY id
LIMIT 100;
```

### Verify Index Usage

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT id, segmentation_type, segmentation_name, data
FROM segmentations
WHERE user_id = 12345 AND id > '0192d4e0-7b8a-7000-8000-000000000100'
ORDER BY id
LIMIT 100;
```

Expected output should show:
- `Index Only Scan`
- `Heap Fetches: 0` (or very low after VACUUM)

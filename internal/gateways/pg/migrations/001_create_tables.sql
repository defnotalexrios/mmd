-- =============================================================================
-- Segmentations Table Schema
-- =============================================================================
--
-- Performance optimizations applied:
--   1. UUID v7 primary key (time-ordered, globally unique, no sequence contention)
--   2. Covering index for index-only scans (avoids heap access)
--   3. PLAIN storage for small JSONB values (avoids TOAST overhead)
--
-- Maintenance requirements:
--   - Run CLUSTER periodically if user_id correlation degrades
--   - VACUUM ANALYZE after bulk imports
--   - Monitor with: SELECT correlation FROM pg_stats WHERE tablename='segmentations'
--
-- =============================================================================

CREATE TABLE IF NOT EXISTS segmentations (
    -- UUID v7: Time-ordered, lexicographically sortable, globally unique
    -- Generated in application (Go) for ordering guarantee
    -- Benefits: efficient cursor pagination, no sequence contention
    -- Tradeoff: 16 bytes vs 8 bytes for BIGINT
    id UUID PRIMARY KEY,

    -- User identifier - queries always filter by this column
    -- Correlation should be ~1.0 after CLUSTER (run periodically)
    user_id INTEGER NOT NULL,

    -- Segmentation type: 'specialty', 'drug', 'patient'
    -- Only 3 distinct values - no index needed (low selectivity)
    segmentation_type VARCHAR(50) NOT NULL,

    -- Segmentation name within type
    segmentation_name VARCHAR(100) NOT NULL,

    -- JSON payload - typically small (~38 bytes average)
    -- PLAIN storage avoids TOAST overhead for small values
    data JSONB NOT NULL,

    -- Audit timestamp
    created_at TIMESTAMP DEFAULT NOW()
);

-- =============================================================================
-- TOAST Storage Optimization
-- =============================================================================
-- Default JSONB storage: EXTENDED (compress + out-of-line for large values)
-- For consistently small values (< 2KB), PLAIN avoids compression overhead
--
-- Check your data: SELECT avg(pg_column_size(data)) FROM segmentations LIMIT 10000;
-- If average > 500 bytes, consider keeping EXTENDED
-- =============================================================================
ALTER TABLE segmentations ALTER COLUMN data SET STORAGE PLAIN;

-- =============================================================================
-- Covering Index for Cursor-Based Pagination
-- =============================================================================
-- Query pattern: SELECT id, segmentation_type, segmentation_name, data
--                WHERE user_id = ? AND id > ?
--                ORDER BY id LIMIT ?
--
-- Standard index: CREATE INDEX ON segmentations(user_id, id)
--   - Requires heap access to fetch segmentation_type, segmentation_name, data
--   - Execution: Index Scan → Heap Fetch → Return
--
-- Covering index with INCLUDE:
--   - All columns stored in index leaf pages
--   - Enables Index Only Scan (no heap access)
--   - Execution: Index Only Scan → Return
--
-- Tradeoffs:
--   - Larger index size (~2x in our case)
--   - Faster queries (76-89% improvement measured)
--   - Requires VACUUM to maintain visibility map
--
-- Verify with: EXPLAIN ANALYZE SELECT ...
--   Look for "Index Only Scan" and "Heap Fetches: 0"
-- =============================================================================
CREATE INDEX IF NOT EXISTS idx_segmentations_user_id_covering
ON segmentations(user_id, id)
INCLUDE (segmentation_type, segmentation_name, data);

-- =============================================================================
-- Post-Import Maintenance (run manually after bulk imports)
-- =============================================================================
--
-- 1. CLUSTER: Physically reorder rows by user_id for cache locality
--    CLUSTER segmentations USING idx_segmentations_user_id_covering;
--
--    - Requires exclusive lock (schedule maintenance window)
--    - Requires 2x table space temporarily
--    - Run when correlation degrades:
--      SELECT correlation FROM pg_stats
--      WHERE tablename='segmentations' AND attname='user_id';
--      (Should be close to 1.0, re-cluster if < 0.9)
--
-- 2. VACUUM ANALYZE: Update visibility map and statistics
--    VACUUM ANALYZE segmentations;
--
--    - Enables index-only scans (updates visibility map)
--    - Updates planner statistics for optimal query plans
--    - Run after CLUSTER and after large imports
--
-- =============================================================================

---- create above / drop below ----

DROP INDEX IF EXISTS idx_segmentations_user_id_covering;
DROP TABLE IF EXISTS segmentations;

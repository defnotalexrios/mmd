# ADR-001: UUID v7 for Primary Keys

## Status

Accepted

## Context

The segmentation system requires unique identifiers for database records that support:
- Efficient cursor-based pagination
- High-throughput concurrent inserts without contention
- Global uniqueness across distributed systems

Traditional approaches include:
1. **Auto-increment integers**: Simple but creates sequence contention under a high load and doesn't support cursor pagination efficiently.
2. **UUID v4 (random)**: Globally unique but random ordering fragments B-tree indexes and prevents time-based queries.
3. **UUID v7 (time-ordered)**: Combines timestamp prefix with randomness for ordering + uniqueness.

## Decision

Use UUID v7 (RFC 9562) as the primary key for segmentation records, generated in the application layer (Go).

## Rationale

### Efficient Cursor Pagination

UUID v7 encodes a Unix timestamp in the most significant bits, making IDs lexicographically ordered by creation time. This enables O(1) cursor pagination:

```sql
SELECT * FROM segmentations
WHERE user_id = $1 AND id > $2  -- cursor is a UUID v7
ORDER BY id
LIMIT $3;
```

The query uses the covering index `(user_id, id)` with a simple range scan. No matter how deep into the result set (page 1 or page 10000), performance is constant.

### No Sequence Contention

Unlike auto-increment IDs that require a centralized sequence, UUID v7 generation is lock-free. Each application instance generates IDs independently using its local clock + randomness. This eliminates a potential bottleneck during bulk imports.

### Insert Performance

Time-ordered UUIDs maintain B-tree locality. New records append near the "right edge" of the index rather than scattering randomly (as with UUID v4). This reduces page splits and improves cache efficiency.

### Tradeoffs

- **Storage**: 16 bytes vs 8 bytes for BIGINT (acceptable for our scale).
- **URL length**: 36 characters vs ~10 digits (acceptable for API responses).
- **Clock dependency**: Requires reasonably synchronized clocks (not strict, ordering is approximate).

## Consequences

### Positive

- Pagination queries are O(1) regardless of offset depth.
- High-throughput imports without sequence contention.
- IDs are roughly time-ordered for debugging/auditing.
- No coordination required between application instances.

### Negative

- Larger storage footprint than integers.
- Requires Go 1.22+ or google/uuid library for v7 support.
- Minor clock skew can cause out-of-order IDs (acceptable for this use case).

## References

- [RFC 9562: Universally Unique IDentifiers (UUIDs)](https://www.rfc-editor.org/rfc/rfc9562)
- [google/uuid Go library](https://github.com/google/uuid)

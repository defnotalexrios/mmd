# ADR-002: Cursor-Based Pagination

## Status

Accepted

## Context

The API needs to support paginated queries for user segmentations. Two common approaches:

1. **Offset-Limit Pagination**: `LIMIT 100 OFFSET 5000`
2. **Cursor-Based Pagination**: `WHERE id > $cursor LIMIT 100`

The segmentation table can have millions of rows per user in extreme cases. Pagination must remain performant regardless of how deep into the result set a client navigates.

## Decision

Implement cursor-based pagination using UUID v7 identifiers as cursors.

API interface:
```
GET /users/{user_id}/segmentations?limit=100&cursor={uuid}
```

Response includes `next_cursor` when more results exist:
```json
{
  "user_id": 123,
  "specialties": [...],
  "next_cursor": "0192d4e0-7b8a-7000-8000-000000000001"
}
```

## Rationale

### O(1) Performance vs O(n)

Offset-limit pagination has O(n) complexity where n is the offset value:

```sql
-- Offset-limit: must scan and discard 10000 rows
SELECT * FROM segmentations WHERE user_id = 1 ORDER BY id LIMIT 100 OFFSET 10000;
```

PostgreSQL must read and skip 10000 rows before returning 100. At page 1000, it skips 100000 rows.

Cursor-based pagination has O(1) complexity:

```sql
-- Cursor: direct B-tree seek to starting point
SELECT * FROM segmentations WHERE user_id = 1 AND id > $cursor ORDER BY id LIMIT 100;
```

The database seeks directly to the cursor position in the index. Page 1 and page 1000 have identical performance.

### Covering Index Optimization

Combined with our covering index:

```sql
CREATE INDEX idx_segmentations_user_id_covering
ON segmentations(user_id, id)
INCLUDE (segmentation_type, segmentation_name, data);
```

The query becomes an Index Only Scan, avoiding heap access entirely. Measured improvement: 76-89% faster than non-covering index.

### Consistency Under Concurrent Writes

Offset-limit pagination breaks when rows are inserted/deleted between requests. A row on page 5 might shift to page 6, causing duplicates or missed rows.

Cursor-based pagination provides stable iteration. The cursor points to a specific row ID; new rows don't affect previously returned results.

### Tradeoffs

- **No random access**: Cannot jump to "page 50" directly (acceptable for this use case).
- **Cursor opacity**: Clients must treat cursors as opaque tokens (by design).
- **Cursor expiry**: If the referenced row is deleted, the cursor still works (returns rows after that position).

## Consequences

### Positive

- Constant-time pagination regardless of depth.
- Consistent results under concurrent modifications.
- Efficient use of covering index.
- Stateless server (no session-stored offsets).

### Negative

- Cannot display "Page X of Y" without an additional count query.
- Cannot jump to arbitrary page numbers.
- Clients must implement the cursor-following logic.

## References

- [Slack Engineering: Evolving API Pagination at Slack](https://slack.engineering/evolving-api-pagination-at-slack/)
- [Use The Index, Luke: No Offset](https://use-the-index-luke.com/no-offset)

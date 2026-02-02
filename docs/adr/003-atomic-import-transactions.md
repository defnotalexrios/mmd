# ADR-003: Atomic Import Transactions

## Status

Accepted

## Context

The CSV importer processes potential millions of rows in batched operations. Several failure modes must be handled:
- Parse errors in CSV data.
- Database connection failures mid-import.
- Application crashes or timeouts.
- Context cancellation (graceful shutdown).

The system needs clear guarantees about data consistency after failures.

## Decision

Wrap the entire CSV import in a single database transaction. All batches are committed atomically at the end, or the entire import rolls back on any error.

```go
tx, err := pool.Begin(ctx)
// ... process all batches within tx ...
if err := tx.Commit(ctx); err != nil {
    return err // deferred rollback handles cleanup
}
```

## Rationale

### All-or-Nothing Semantics

With a single transaction:
- Success: All rows are visible atomically after commit.
- Failure: Zero rows are visible (rollback).

This eliminates partial import states where downstream systems might see incomplete data.

### Simplified Error Recovery

Without atomic transactions, failures leave the database in an unknown state:
- Which batches succeeded?
- How many rows were imported?
- Should we retry from the beginning or resume?

With atomic transactions, recovery is simple: re-run the import. The database is guaranteed to be in the pre-import state.

### Batch Operations Within Transaction

We still batch rows for efficiency (10000 rows per COPY operation), but all batches execute within the same transaction:

```go
for batch := range batches {
    _, err := executor.Execute(ctx, func(execCtx context.Context) (int64, error) {
        return copyBatchTx(execCtx, tx, batch)  // tx is the outer transaction
    })
    if err != nil {
        return err  // triggers rollback
    }
}
```

The resilience executor handles transient errors (retries, circuit breaker) at the batch level, but persistent failures fail the entire import.

### Strict Mode Option

For production imports where data quality is critical:

```go
ImportCSV(ctx, pool, path, batchSize, strictMode=true, resilience)
```

Strict mode fails immediately on any parse error, ensuring no partial data from malformed files.

### Tradeoffs

- **Memory**: Transaction holds write locks; very large imports may stress PostgreSQL's lock table.
- **Duration**: Long-running transactions block autovacuum on affected rows.
- **Recovery**: Full re-import on failure vs. resume-from-checkpoint.

For our scale (millions of rows, not billions), single-transaction atomicity is acceptable. Very large imports should be split into separate files.

## Consequences

### Positive

- Guaranteed data consistency after any failure.
- Simple error recovery (re-run import).
- No orphaned/partial data states.
- Clear semantics for downstream consumers.

### Negative

- Long-running transaction may block other operations.
- Full rollback on late failures (progress lost).
- Memory overhead for transaction state.
- Not suitable for multi-hour imports.

## Alternatives Considered

### Batch-Level Transactions

Commit each batch independently. Partial data visible after failures.

Rejected: Complicates error recovery and leaves database in inconsistent states.

### Checkpoint/Resume

Track progress externally, resume from last successful batch.

Rejected: Adds complexity for a use case that doesn't require it. Can be added later if import sizes grow significantly.

## References

- [PostgreSQL COPY documentation](https://www.postgresql.org/docs/current/sql-copy.html)
- [pgx CopyFrom API](https://pkg.go.dev/github.com/jackc/pgx/v5#Conn.CopyFrom)

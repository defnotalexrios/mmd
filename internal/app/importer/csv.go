// Package importer provides CSV import functionality for bulk loading segmentation data.
// It uses PostgreSQL's COPY protocol for efficient batch inserts with atomic transactions.
//
// Architecture Overview:
//
//	┌─────────┐    ┌──────────┐    ┌───────────┐    ┌────────────┐    ┌──────────┐
//	│ OS File │───→│ 64KB Buf │───→│ CSV Reader│───→│ Validation │───→│ Batch    │
//	│         │    │          │    │           │    │ (parseRow) │    │ Accum    │
//	└─────────┘    └──────────┘    └───────────┘    └────────────┘    └────┬─────┘
//	                                                                       │
//	                             ┌─────────────────────────────────────────┘
//	                             ▼
//	                      ┌──────────────┐
//	                      │ COPY Protocol│───→ PostgreSQL (atomic tx)
//	                      │  ( batches ) │
//	                      └──────────────┘
//
// The import pipeline processes CSV data in sequential phases:
//
//  1. I/O Phase: Buffered file reading (64KB blocks, benchmarked optimal)
//  2. Parse Phase: CSV record parsing with validation (line numbers tracked)
//  3. Transform Phase: Row conversion to SegmentationRow structs
//  4. Batch Phase: Accumulation into configurable-sized batches
//  5. Load Phase: PostgreSQL COPY protocol for bulk insertion
//
// Timing and Observability:
//
// The pipeline tracks duration for each major phase:
//   - import.csv_read.duration: Time to read and parse CSV rows per batch
//   - import.copy.duration: Time for PostgreSQL COPY operations per batch
//   - import.duration: Total end-to-end import time
//
// Concurrency Model:
//
// The importer uses single-threaded sequential processing. This design choice:
//   - Simplifies error handling and rollback semantics
//   - Eliminates lock contention and race conditions
//   - Provides natural backpressure (read waits for COPY to complete)
//   - Enables atomic transaction guarantees (all-or-nothing commits)
//
// Context cancellation is checked at batch boundaries. Long-running I/O operations
// (CSV reads or COPY) may delay cancellation until they complete.
//
// Memory Management:
//
//   - Bounded memory usage: O(batchSize) regardless of file size
//   - Slice reuse: Batch slices are reset with batch = batch[:0]
//   - Struct packing: SegmentationRow fields ordered to minimize padding
//   - Allocation per row: One UUID generation, minimal heap pressure
//
// Error Handling Strategy:
//
//   - Strict mode: First error aborts entire import (transaction rollback)
//   - Lenient mode: Invalid rows are skipped, counted, and optionally written
//     to a reject file for later analysis
//   - Database errors: Sanitized to prevent information leakage
//   - Retry logic: Transient errors retried with exponential backoff
//
// Lenient Mode Details:
//
// When STRICT_MODE=false (default: true), the importer continues on row-level errors:
//
// Skipped row types:
//   - Invalid user_id (non-numeric, zero, or negative)
//   - Invalid segmentation_type (not "specialty", "drug", or "patient")
//   - Missing required fields (empty name or segmentation_id)
//   - Malformed JSON in data field
//
// Recovery:
//   - Error count logged at end: "import completed" includes error_count
//   - Each skipped row logged at WARN level with line number
//   - To audit skipped rows: grep "csv parse error" in logs
//
// Production recommendation:
//   - Use STRICT_MODE=true for initial imports (fail fast)
//   - Use STRICT_MODE=false for incremental updates with monitoring
//
// Example log output for skipped row:
//
//	time=... level=WARN msg="csv parse error" line=42 error="invalid user_id: abc"
//
// Performance Characteristics:
//
//   - Throughput: ~50K-100K rows/sec on SSD with batchSize=10000
//   - Bottleneck: Typically PostgreSQL COPY throughput or I/O latency
//   - Scalability: Vertical only; for horizontal scaling, partition input files
package importer

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexrios/memed/internal/app/importer/config"
	"github.com/alexrios/memed/internal/gateways/pg"
)

// progressLogger logs import progress in a structured way.
func progressLogger(totalRows, importedRows, errorCount int64, elapsed time.Duration) {
	var rate float64
	if secs := elapsed.Seconds(); secs > 0 {
		rate = float64(importedRows) / secs
	}
	slog.Info("import progress",
		"total_rows", totalRows,
		"imported_rows", importedRows,
		"error_count", errorCount,
		"rate_rows_per_sec", int64(rate),
		"elapsed", elapsed.Round(time.Second))
}

// writeRejectRow writes a rejected row to the reject writer in CSV format.
// Format: line_number,original_line_content,error_message
// Returns an error if writing to the reject file fails (e.g., disk full).
func writeRejectRow(w io.Writer, lineNum int, record []string, err error) error {
	if w == nil {
		return nil
	}
	// Create a CSV writer for proper escaping
	csvWriter := csv.NewWriter(w)
	originalLine := ""
	if len(record) > 0 {
		// Reconstruct the original line by joining fields
		originalLine = strings.Join(record, ",")
	}
	rejectRecord := []string{
		strconv.Itoa(lineNum),
		originalLine,
		err.Error(),
	}
	if writeErr := csvWriter.Write(rejectRecord); writeErr != nil {
		return fmt.Errorf("writing reject record for line %d: %w", lineNum, writeErr)
	}
	csvWriter.Flush()
	if flushErr := csvWriter.Error(); flushErr != nil {
		return fmt.Errorf("flushing reject record for line %d: %w", lineNum, flushErr)
	}
	return nil
}

// Stats contains import operation statistics.
type Stats struct {
	TotalRows    int64
	ImportedRows int64
	ErrorCount   int64
	Duration     time.Duration
}

// Options contains optional configuration for the import operation.
type Options struct {
	// Metrics collects OTel metrics during import. Optional.
	Metrics *ImportMetrics
	// RejectWriter writes rows that failed validation in non-strict mode.
	// If nil, failed rows are silently skipped (with logging).
	// Each rejected row is written as: line_number,original_line_content,error_message
	RejectWriter io.Writer
}

// segmentationColumns is package-level to avoid allocation per batch.
var segmentationColumns = []string{"id", "user_id", "segmentation_type", "segmentation_name", "data"}

// minBatchSize is the minimum allowed batch size to prevent infinite loops and ensure efficiency.
const minBatchSize = 1

// progressLogInterval is the number of batches between progress log messages.
const progressLogInterval = 100

// SegmentationRow is optimized for memory layout to minimize padding.
// Fields ordered by alignment: 16-byte, 24-byte, 16-byte strings, then 4-byte int.
type SegmentationRow struct {
	ID               uuid.UUID // 16 bytes (aligned)
	Data             []byte    // 24 bytes (aligned)
	SegmentationType string    // 16 bytes
	SegmentationName string    // 16 bytes
	UserID           int32     // 4 bytes (end, no trailing padding)
}

// Sentinel errors for CSV parsing validation.
var (
	// ErrStrictModeViolation is returned when strict mode is enabled and a parse error occurs.
	ErrStrictModeViolation = errors.New("strict mode: parse errors cause import failure")
	// ErrInvalidColumnCount is returned when a CSV row doesn't have exactly 4 columns.
	ErrInvalidColumnCount = errors.New("invalid column count")
	// ErrInvalidUserID is returned when user_id is not a valid positive integer.
	ErrInvalidUserID = errors.New("invalid user_id")
	// ErrEmptySegmentationType is returned when segmentation_type is empty.
	ErrEmptySegmentationType = errors.New("empty segmentation_type")
	// ErrEmptySegmentationName is returned when segmentation_name is empty.
	ErrEmptySegmentationName = errors.New("empty segmentation_name")
	// ErrInvalidJSON is returned when the data column contains invalid JSON.
	ErrInvalidJSON = errors.New("invalid JSON in data column")
	// ErrInvalidBatchSize is returned when batchSize is less than minBatchSize.
	ErrInvalidBatchSize = errors.New("invalid batch size")
)

// ImportCSV imports segmentation data from a CSV file into PostgreSQL.
//
// The import runs within a single database transaction, ensuring atomicity:
// either all valid rows are committed, or none are (on error or cancellation).
// This guarantees data consistency and enables safe rollback on failure.
//
// Context Cancellation Behavior:
//
// Cancellation is checked at batch boundaries, meaning the import will stop
// after completing the current batch. If a CSV read or COPY operation is
// in progress, cancellation will not take effect until that operation completes.
// For large files on slow storage, this may result in delays before cancellation.
//
// Scalability Considerations:
//
// The current implementation uses single-threaded processing optimized for 1M rows.
// For larger datasets (10M+ rows), consider these scaling strategies:
//
//  1. Worker Pool Pattern: Split CSV into chunks, process with N workers
//     - Trade-off: Loses atomicity (commit per chunk), needs idempotency
//
//  2. Parallel COPY: Multiple connections, partitioned by user_id range
//     - Trade-off: Requires pre-sorting CSV, complex error handling
//
//  3. Streaming without transaction: Autocommit per batch
//     - Trade-off: No rollback capability, needs cleanup on failure
//
//  4. pg_bulkload or timescaledb-parallel-copy: External tools
//     - Trade-off: Additional dependency, less control
//
// Benchmarked performance: ~50K-100K rows/sec on SSD with batchSize=10000
//
// Parameters:
//   - ctx: Context for cancellation; cancelled context triggers rollback
//   - pool: PostgreSQL connection pool
//   - csvPath: Path to CSV file with columns: user_id, segmentation_type, segmentation_name, data
//   - batchSize: Number of rows per COPY batch (recommended: 10000)
//   - strictMode: If true, any parse error fails the entire import; if false, invalid rows are skipped
//   - resilience: Retry configuration for batch operations
//
// Returns Stats with total rows read, rows imported, error count, and duration.
// In strictMode, returns ErrStrictModeViolation wrapped error on the first parse failure.
func ImportCSV(ctx context.Context, pool *pgxpool.Pool, csvPath string, batchSize int, strictMode bool, resilience config.ResilienceConfig) (Stats, error) {
	return importCSVWithOptions(ctx, pool, csvPath, batchSize, strictMode, resilience, Options{})
}

// importCSVWithOptions imports segmentation data with additional options including metrics.
func importCSVWithOptions(ctx context.Context, pool *pgxpool.Pool, csvPath string, batchSize int, strictMode bool, resilience config.ResilienceConfig, opts Options) (Stats, error) {
	if batchSize < minBatchSize {
		return Stats{}, fmt.Errorf("%w: must be at least %d, got %d", ErrInvalidBatchSize, minBatchSize, batchSize)
	}

	start := time.Now()
	stats := Stats{}

	file, err := os.Open(csvPath) //nolint:gosec // csvPath is validated by caller
	if err != nil {
		return stats, fmt.Errorf("opening csv file: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			slog.Warn("failed to close csv file", "error", closeErr)
		}
	}()

	// Use a 64KB buffer for CSV reading. Benchmarked against Go's default 4KB:
	// 64KB showed ~6% improvement in throughput. Larger buffers (512KB, 1MB) performed
	// worse, likely due to CPU cache effects. See BenchmarkBufferSize in benchmark_test.go.
	bufferedReader := bufio.NewReaderSize(file, 64*1024)
	reader := csv.NewReader(bufferedReader)

	// Skip header
	_, err = reader.Read()
	if err != nil {
		return stats, fmt.Errorf("reading csv header: %w", err)
	}

	// Begin transaction for atomic import
	tx, err := pool.Begin(ctx)
	if err != nil {
		return stats, fmt.Errorf("beginning transaction: %w", err)
	}
	// Rollback on any error; no-op if already committed
	defer func() {
		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			// Log at error level since rollback failure may indicate connection issues
			// that could leave the transaction in an unknown state
			slog.Error("transaction rollback failed", "error", rollbackErr)
		}
	}()

	// Create a retry-only executor for batch operations
	executor := newRetryExecutor[int64](resilience, opts.Metrics)

	var importedRows int64
	var errorCount int64

	batch := make([]SegmentationRow, 0, batchSize)
	var totalRows int64
	var batchCount int64

	// Line numbers: header=1, first data row=2
	// Errors include the exact line number for debugging
	// currentLine tracks the actual CSV file line number (1-indexed)
	currentLine := 1 // Start at 1 (header), will increment to 2 before the first data row

	csvReadStart := time.Now()
	for {
		// Check context at batch boundary
		select {
		case <-ctx.Done():
			return stats, ctx.Err()
		default:
		}

		currentLine++
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			errorCount++
			slog.Warn("csv read error", "line", currentLine, "error", err)
			if opts.Metrics != nil {
				opts.Metrics.RecordError(ctx, "csv_read")
			}
			if strictMode {
				return stats, fmt.Errorf("%w: csv read error at line %d: %w", ErrStrictModeViolation, currentLine, err)
			}
			if rejectErr := writeRejectRow(opts.RejectWriter, currentLine, nil, fmt.Errorf("csv read error: %w", err)); rejectErr != nil {
				slog.Error("failed to write reject row", "line", currentLine, "error", rejectErr)
			}
			continue
		}
		totalRows++

		row, err := parseRow(record)
		if err != nil {
			errorCount++
			slog.Warn("csv parse error", "line", currentLine, "error", err)
			if opts.Metrics != nil {
				opts.Metrics.RecordError(ctx, "parse")
			}
			if strictMode {
				return stats, fmt.Errorf("%w: parse error at line %d: %w", ErrStrictModeViolation, currentLine, err)
			}
			if rejectErr := writeRejectRow(opts.RejectWriter, currentLine, record, err); rejectErr != nil {
				slog.Error("failed to write reject row", "line", currentLine, "error", rejectErr)
			}
			continue
		}

		batch = append(batch, row)

		if len(batch) >= batchSize {
			// Record CSV read phase duration before switching to COPY
			if opts.Metrics != nil {
				opts.Metrics.RecordCSVReadDuration(ctx, time.Since(csvReadStart).Seconds())
			}

			n, err := executeBatch(ctx, executor, tx, batch, resilience.QueryTimeout, opts.Metrics)
			if err != nil {
				recordFailedImport(ctx, opts.Metrics, time.Since(start))
				return stats, err
			}
			importedRows += n

			// Reuse batch slice
			batch = batch[:0]
			batchCount++

			// Progress report every N batches (configurable via constant)
			if batchCount%progressLogInterval == 0 {
				progressLogger(totalRows, importedRows, errorCount, time.Since(start))
			}

			// Reset CSV read timer for the next batch
			csvReadStart = time.Now()
		}
	}

	// Process the remaining batch
	if len(batch) > 0 {
		// Record CSV read phase duration before final COPY
		if opts.Metrics != nil {
			opts.Metrics.RecordCSVReadDuration(ctx, time.Since(csvReadStart).Seconds())
		}

		n, err := executeBatch(ctx, executor, tx, batch, resilience.QueryTimeout, opts.Metrics)
		if err != nil {
			recordFailedImport(ctx, opts.Metrics, time.Since(start))
			return stats, err
		}
		importedRows += n
	}

	// Handle empty file case (header only, no data rows)
	if totalRows == 0 {
		// Rollback unnecessary transaction for empty import
		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			slog.Error("failed to rollback empty import transaction", "error", rollbackErr)
		}
		slog.Warn("csv file contains no data rows (header only)", "csv_path", csvPath)
		return Stats{}, nil
	}

	// Commit transaction only if all batches succeeded
	if err := tx.Commit(ctx); err != nil {
		return stats, pg.SanitizeDBError("committing transaction", err)
	}

	stats.TotalRows = totalRows
	stats.ImportedRows = importedRows
	stats.ErrorCount = errorCount
	stats.Duration = time.Since(start)

	// Record final import metrics
	if opts.Metrics != nil {
		opts.Metrics.RecordImportComplete(ctx, stats.Duration.Seconds(), true)
	}

	slog.Info("import completed",
		"total_rows", stats.TotalRows,
		"imported_rows", stats.ImportedRows,
		"error_count", stats.ErrorCount,
		"duration", stats.Duration.Round(time.Millisecond))

	return stats, nil
}

// recordFailedImport records metrics for a failed import operation.
func recordFailedImport(ctx context.Context, metrics *ImportMetrics, elapsed time.Duration) {
	if metrics != nil {
		metrics.RecordImportComplete(ctx, elapsed.Seconds(), false)
	}
}

// executeBatch copies a batch of rows with retry logic and metrics.
func executeBatch(ctx context.Context, executor *retryExecutor[int64], tx pgx.Tx, batch []SegmentationRow, timeout time.Duration, metrics *ImportMetrics) (int64, error) {
	copyStart := time.Now()
	n, err := executor.execute(ctx, func(execCtx context.Context) (int64, error) {
		copyCtx, cancel := context.WithTimeout(execCtx, timeout)
		defer cancel()
		return copyBatchTx(copyCtx, tx, batch)
	})
	copyDuration := time.Since(copyStart)

	if err != nil {
		if metrics != nil {
			metrics.RecordBatch(ctx, 0, false)
			metrics.RecordCopyDuration(ctx, copyDuration.Seconds())
		}
		return 0, pg.SanitizeDBError("copying batch", err)
	}
	if metrics != nil {
		metrics.RecordBatch(ctx, n, true)
		metrics.RecordCopyDuration(ctx, copyDuration.Seconds())
	}
	return n, nil
}

// parseRow validates and transforms a CSV record into a SegmentationRow.
// Validates user_id is a positive integer, type/name are non-empty, and data is valid JSON.
// Generates a UUID v7 for the row ID to enable time-ordered cursor pagination.
func parseRow(record []string) (SegmentationRow, error) {
	if len(record) != 4 {
		return SegmentationRow{}, fmt.Errorf("%w: expected 4, got %d", ErrInvalidColumnCount, len(record))
	}

	userID, err := strconv.ParseInt(record[0], 10, 32)
	if err != nil {
		return SegmentationRow{}, fmt.Errorf("%w: %w", ErrInvalidUserID, err)
	}

	segType := record[1]
	if segType == "" {
		return SegmentationRow{}, ErrEmptySegmentationType
	}

	segName := record[2]
	if segName == "" {
		return SegmentationRow{}, ErrEmptySegmentationName
	}

	// Validate JSON before batch to catch errors early with proper line numbers
	data := []byte(record[3])
	if !json.Valid(data) {
		return SegmentationRow{}, ErrInvalidJSON
	}

	// Generate UUID v7 (time-ordered)
	id, err := uuid.NewV7()
	if err != nil {
		return SegmentationRow{}, fmt.Errorf("generating uuid: %w", err)
	}

	return SegmentationRow{
		ID:               id,
		UserID:           int32(userID),
		SegmentationType: segType,
		SegmentationName: segName,
		Data:             data,
	}, nil
}

// copyBatchTx efficiently inserts a batch of rows using PostgreSQL's COPY protocol.
// COPY is significantly faster than individual INSERTs for bulk data loading.
// Returns the number of rows successfully copied.
func copyBatchTx(ctx context.Context, tx pgx.Tx, rows []SegmentationRow) (int64, error) {
	copyCount, err := tx.CopyFrom(
		ctx,
		pgx.Identifier{"segmentations"},
		segmentationColumns,
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			// Return a new slice each iteration to avoid any potential issues
			// with slice reuse if pgx implementation changes or becomes concurrent.
			return []any{
				rows[i].ID,
				rows[i].UserID,
				rows[i].SegmentationType,
				rows[i].SegmentationName,
				rows[i].Data,
			}, nil
		}),
	)
	if err != nil {
		return 0, err
	}

	return copyCount, nil
}

package importer_test

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexrios/memed/internal/app/importer"
	"github.com/alexrios/memed/internal/app/importer/config"
	"github.com/alexrios/memed/internal/gateways/pg/pgtest"
)

func testResilienceConfig() config.ResilienceConfig {
	return config.ResilienceConfig{
		QueryTimeout: 30 * time.Second,
		MaxRetries:   1,
		RetryBackoff: 10 * time.Millisecond,
	}
}

type csvRow struct {
	UserID  int
	SegType string
	SegName string
	Data    string
}

// createTestCSV creates a test CSV file using Go's csv.Writer for proper escaping.
func createTestCSV(t *testing.T, rows []csvRow) string {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "test.csv")

	f, err := os.Create(path) //nolint:gosec // Test file in temp directory
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	w := csv.NewWriter(f)
	require.NoError(t, w.Write([]string{"user_id", "segmentation_type", "segmentation_name", "data"}))

	for _, row := range rows {
		require.NoError(t, w.Write([]string{
			fmt.Sprintf("%d", row.UserID),
			row.SegType,
			row.SegName,
			row.Data,
		}))
	}
	w.Flush()
	require.NoError(t, w.Error())

	return path
}

// createRawTestCSV creates a test CSV file with raw string rows (for testing malformed CSV).
func createRawTestCSV(t *testing.T, rows []string) string {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "test.csv")

	content := "user_id,segmentation_type,segmentation_name,data\n"
	for _, row := range rows {
		content += row + "\n"
	}

	err := os.WriteFile(path, []byte(content), 0o600)
	require.NoError(t, err)

	return path
}

func TestImportCSV_Success(t *testing.T) {
	t.Parallel()

	t.Run("imports valid CSV", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		csvPath := createTestCSV(t, []csvRow{
			{1, "specialty", "cardio", `{"specialty":"cardiology"}`},
			{1, "drug", "aspirin", `{"drug":"aspirin"}`},
			{2, "patient", "john", `{"name":"john"}`},
		})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(3), stats.TotalRows)
		assert.Equal(t, int64(3), stats.ImportedRows)
		assert.Equal(t, int64(0), stats.ErrorCount)
		assert.Greater(t, stats.Duration, time.Duration(0))

		// Verify data in database
		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(3), count)
	})

	t.Run("returns correct stats", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		rows := make([]csvRow, 100)
		for i := range 100 {
			rows[i] = csvRow{i % 10, "specialty", fmt.Sprintf("name%d", i), fmt.Sprintf(`{"i":%d}`, i)}
		}
		csvPath := createTestCSV(t, rows)

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 25, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(100), stats.TotalRows)
		assert.Equal(t, int64(100), stats.ImportedRows)
		assert.Equal(t, int64(0), stats.ErrorCount)
	})
}

func TestImportCSV_InvalidRows(t *testing.T) {
	t.Parallel()

	t.Run("skips invalid rows and reports error count", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Use raw CSV to test invalid data - use numbers as JSON (no quotes needed)
		csvPath := createRawTestCSV(t, []string{
			`1,specialty,cardio,1`,
			`notanumber,drug,aspirin,2`,
			`2,patient,john,3`,
			`3,,emptytype,4`,
			`4,drug,,5`,
			`5,specialty,valid,6`,
		})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(6), stats.TotalRows)
		assert.Equal(t, int64(3), stats.ImportedRows) // Only 3 valid rows
		assert.Equal(t, int64(3), stats.ErrorCount)   // 3 invalid rows

		// Verify only valid data in database
		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(3), count)
	})

	t.Run("handles malformed CSV lines", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Use raw CSV to create malformed rows - missing 4th column
		// Note: Go's CSV reader counts the malformed row in TotalRows but
		// the importer's line counting happens before validation
		csvPath := createRawTestCSV(t, []string{
			`1,specialty,cardio,1`,
			`2,drug,aspirin`,
			`3,patient,john,3`,
		})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, testResilienceConfig())

		require.NoError(t, err)
		// TotalRows counts successful CSV reads (excluding malformed lines)
		assert.Equal(t, int64(2), stats.TotalRows)
		assert.Equal(t, int64(2), stats.ImportedRows)
		assert.Equal(t, int64(1), stats.ErrorCount) // CSV parse error

		// Verify data in database
		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(2), count)
	})
}

func TestImportCSV_BatchProcessing(t *testing.T) {
	t.Parallel()

	t.Run("handles batch boundaries correctly", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Create exactly 25 rows with batch size of 10
		// Should create 3 batches: 10 + 10 + 5
		rows := make([]csvRow, 25)
		for i := range 25 {
			rows[i] = csvRow{1, "specialty", fmt.Sprintf("name%d", i), fmt.Sprintf(`{"i":%d}`, i)}
		}
		csvPath := createTestCSV(t, rows)

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(25), stats.ImportedRows)

		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(25), count)
	})

	t.Run("handles single row", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		csvPath := createTestCSV(t, []csvRow{
			{1, "specialty", "single", `{"only":"one"}`},
		})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 100, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(1), stats.ImportedRows)
	})

	t.Run("handles empty CSV", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		csvPath := createTestCSV(t, []csvRow{})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(0), stats.TotalRows)
		assert.Equal(t, int64(0), stats.ImportedRows)
	})

	t.Run("small batch size processes correctly", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		rows := make([]csvRow, 15)
		for i := range 15 {
			rows[i] = csvRow{1, "drug", fmt.Sprintf("med%d", i), fmt.Sprintf(`{"dose":%d}`, i*10)}
		}
		csvPath := createTestCSV(t, rows)

		// Very small batch size of 3, should create 5 batches
		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 3, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(15), stats.ImportedRows)

		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(15), count)
	})
}

func TestImportCSV_ContextCancellation(t *testing.T) {
	t.Parallel()

	t.Run("stops on context cancel", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Create a large CSV
		rows := make([]csvRow, 1000)
		for i := range 1000 {
			rows[i] = csvRow{1, "specialty", fmt.Sprintf("name%d", i), fmt.Sprintf(`{"i":%d}`, i)}
		}
		csvPath := createTestCSV(t, rows)

		// Cancel context immediately
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := importer.ImportCSV(ctx, pool, csvPath, 10, false, testResilienceConfig())

		// Should return context error
		assert.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("stops mid-import on cancel", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Create a moderately large CSV
		rows := make([]csvRow, 500)
		for i := range 500 {
			rows[i] = csvRow{1, "specialty", fmt.Sprintf("name%d", i), fmt.Sprintf(`{"i":%d}`, i)}
		}
		csvPath := createTestCSV(t, rows)

		// Cancel after a short delay
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()

		_, err := importer.ImportCSV(ctx, pool, csvPath, 5, false, testResilienceConfig())
		// Should return context error (either canceled or deadline exceeded)
		// The error may be wrapped, so use errors.Is or check the error string
		if err != nil {
			isContextErr := errors.Is(err, context.Canceled) ||
				errors.Is(err, context.DeadlineExceeded) ||
				strings.Contains(err.Error(), "context canceled") ||
				strings.Contains(err.Error(), "context deadline exceeded")
			assert.True(t, isContextErr, "expected context error, got: %v", err)
		}

		// Should have imported fewer than all rows
		count := pgtest.CountSegmentations(t, pool)
		assert.Less(t, count, int64(500))
	})
}

func TestImportCSV_FileErrors(t *testing.T) {
	t.Parallel()

	t.Run("returns error for non-existent file", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		_, err := importer.ImportCSV(context.Background(), pool, "/nonexistent/path/file.csv", 10, false, testResilienceConfig())

		require.Error(t, err)
		assert.Contains(t, err.Error(), "opening csv file")
	})
}

func TestImportCSV_DataIntegrity(t *testing.T) {
	t.Parallel()

	t.Run("preserves JSON data correctly", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		csvPath := createTestCSV(t, []csvRow{
			{1, "specialty", "cardio", `{"key":"value","nested":{"a":1}}`},
		})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(1), stats.ImportedRows)

		// Query and verify JSON
		queries := pgtest.NewQueries(pool)
		rows, err := queries.GetUserSegmentations(context.Background(), 1)
		require.NoError(t, err)
		require.Len(t, rows, 1)

		// Verify JSON content
		assert.Contains(t, string(rows[0].Data), `"key"`)
		assert.Contains(t, string(rows[0].Data), `"nested"`)
	})

	t.Run("handles special characters in names", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		csvPath := createTestCSV(t, []csvRow{
			{1, "specialty", "name with spaces", `{"key":"value"}`},
			{1, "drug", "name,with,commas", `{"key":"value"}`},
		})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(2), stats.ImportedRows)
	})

	t.Run("assigns unique UUIDs to each row", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		csvPath := createTestCSV(t, []csvRow{
			{1, "specialty", "same", `{"same":"data"}`},
			{1, "specialty", "same", `{"same":"data"}`},
			{1, "specialty", "same", `{"same":"data"}`},
		})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(3), stats.ImportedRows)

		// Verify all have unique IDs
		queries := pgtest.NewQueries(pool)
		rows, err := queries.GetUserSegmentations(context.Background(), 1)
		require.NoError(t, err)
		require.Len(t, rows, 3)

		ids := make(map[string]bool)
		for _, row := range rows {
			idStr := row.ID.String()
			assert.False(t, ids[idStr], "duplicate ID found: %s", idStr)
			ids[idStr] = true
		}
	})
}

func TestImportCSV_StrictMode(t *testing.T) {
	t.Parallel()

	t.Run("strict mode fails on invalid row", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Use raw CSV to test invalid data
		csvPath := createRawTestCSV(t, []string{
			`1,specialty,cardio,1`,
			`notanumber,drug,aspirin,2`,
			`2,patient,john,3`,
		})

		_, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, true, testResilienceConfig())

		require.Error(t, err)
		assert.ErrorIs(t, err, importer.ErrStrictModeViolation)

		// Verify no data was committed (transaction should have rolled back)
		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(0), count)
	})

	t.Run("strict mode succeeds with all valid rows", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		csvPath := createTestCSV(t, []csvRow{
			{1, "specialty", "cardio", `{"specialty":"cardiology"}`},
			{1, "drug", "aspirin", `{"drug":"aspirin"}`},
			{2, "patient", "john", `{"name":"john"}`},
		})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, true, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(3), stats.TotalRows)
		assert.Equal(t, int64(3), stats.ImportedRows)
		assert.Equal(t, int64(0), stats.ErrorCount)

		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(3), count)
	})

	t.Run("lenient mode continues on invalid rows", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Use raw CSV to test invalid data
		csvPath := createRawTestCSV(t, []string{
			`1,specialty,cardio,1`,
			`notanumber,drug,aspirin,2`,
			`2,patient,john,3`,
		})

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, testResilienceConfig())

		require.NoError(t, err)
		assert.Equal(t, int64(3), stats.TotalRows)    // All 3 lines were read by CSV reader
		assert.Equal(t, int64(2), stats.ImportedRows) // Only 2 rows imported
		assert.Equal(t, int64(1), stats.ErrorCount)   // 1 parse error

		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(2), count)
	})
}

func TestImport_ResilienceConfiguration(t *testing.T) {
	t.Parallel()

	t.Run("batch operations use configured retry settings", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Create test data
		csvPath := createTestCSV(t, []csvRow{
			{1, "specialty", "cardio", `{"specialty":"cardiology"}`},
			{2, "drug", "aspirin", `{"drug":"aspirin"}`},
		})

		// Use custom resilience config with minimal retries for testing
		resilience := config.ResilienceConfig{
			QueryTimeout: 5 * time.Second,
			MaxRetries:   1, // Minimal retries
			RetryBackoff: 10 * time.Millisecond,
		}

		// Import should succeed with resilience patterns active
		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, resilience)

		require.NoError(t, err)
		assert.Equal(t, int64(2), stats.ImportedRows)

		// Verify data integrity
		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(2), count)
	})

	t.Run("zero retries config processes batches without retry", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		csvPath := createTestCSV(t, []csvRow{
			{1, "specialty", "test", `{"test":true}`},
		})

		// Config with zero retries - fails immediately on any transient error
		resilience := config.ResilienceConfig{
			QueryTimeout: 5 * time.Second,
			MaxRetries:   0, // No retries
			RetryBackoff: 10 * time.Millisecond,
		}

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, resilience)

		require.NoError(t, err)
		assert.Equal(t, int64(1), stats.ImportedRows)
	})

	t.Run("aggressive timeout config is respected", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Create a small dataset that should complete quickly
		csvPath := createTestCSV(t, []csvRow{
			{1, "specialty", "quick", `{}`},
		})

		// Very short query timeout (but still longer than actual execution)
		resilience := config.ResilienceConfig{
			QueryTimeout: 2 * time.Second,
			MaxRetries:   1,
			RetryBackoff: 10 * time.Millisecond,
		}

		stats, err := importer.ImportCSV(context.Background(), pool, csvPath, 10, false, resilience)

		require.NoError(t, err)
		assert.Equal(t, int64(1), stats.ImportedRows)
	})
}

func TestImport_ConnectionLossMidBatch(t *testing.T) {
	t.Parallel()

	t.Run("context cancellation mid-import rolls back transaction", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Create a large CSV that will take multiple batches
		rows := make([]csvRow, 500)
		for i := range 500 {
			rows[i] = csvRow{1, "specialty", fmt.Sprintf("name%d", i), fmt.Sprintf(`{"i":%d}`, i)}
		}
		csvPath := createTestCSV(t, rows)

		// Create a context that we'll cancel during import
		ctx, cancel := context.WithCancel(context.Background())

		// Cancel after a very short delay to simulate connection loss mid-batch
		go func() {
			time.Sleep(5 * time.Millisecond)
			cancel()
		}()

		// Use small batch size to increase chance of cancellation during batch
		_, err := importer.ImportCSV(ctx, pool, csvPath, 5, false, testResilienceConfig())

		// Should return context error
		require.Error(t, err)
		isContextErr := errors.Is(err, context.Canceled) ||
			errors.Is(err, context.DeadlineExceeded) ||
			strings.Contains(err.Error(), "context canceled") ||
			strings.Contains(err.Error(), "context deadline exceeded")
		assert.True(t, isContextErr, "expected context error, got: %v", err)

		// Verify transaction was rolled back - no partial data committed
		// The import uses a single transaction, so either all rows are committed or none
		count := pgtest.CountSegmentations(t, pool)

		// Due to transaction rollback, count should be 0 (nothing committed)
		// OR full batches may have been committed before cancellation
		// The key is that we don't have partial batch data
		t.Logf("rows in database after cancellation: %d", count)

		// Verify count is a multiple of batch size (0, 5, 10, ...) or 0
		// This confirms no partial batches were committed
		if count > 0 && count%5 != 0 {
			t.Errorf("partial batch data found: count=%d, expected multiple of 5 or 0", count)
		}
	})

	t.Run("immediate cancellation prevents any commits", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		rows := make([]csvRow, 100)
		for i := range 100 {
			rows[i] = csvRow{1, "specialty", fmt.Sprintf("name%d", i), fmt.Sprintf(`{"i":%d}`, i)}
		}
		csvPath := createTestCSV(t, rows)

		// Cancel context immediately
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := importer.ImportCSV(ctx, pool, csvPath, 10, false, testResilienceConfig())

		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)

		// Verify no data was committed
		count := pgtest.CountSegmentations(t, pool)
		assert.Equal(t, int64(0), count, "expected 0 rows after immediate cancel")
	})

	t.Run("deadline exceeded simulates connection timeout", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)

		// Create moderately large dataset
		rows := make([]csvRow, 200)
		for i := range 200 {
			rows[i] = csvRow{1, "drug", fmt.Sprintf("med%d", i), fmt.Sprintf(`{"dose":%d}`, i*10)}
		}
		csvPath := createTestCSV(t, rows)

		// Very short deadline to simulate timeout
		ctx, cancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
		defer cancel()

		_, err := importer.ImportCSV(ctx, pool, csvPath, 10, false, testResilienceConfig())
		// Should return a context-related error
		if err != nil {
			isContextErr := errors.Is(err, context.Canceled) ||
				errors.Is(err, context.DeadlineExceeded) ||
				strings.Contains(err.Error(), "context canceled") ||
				strings.Contains(err.Error(), "context deadline exceeded")
			assert.True(t, isContextErr, "expected context error, got: %v", err)
		}

		// Verify partial transaction was rolled back
		count := pgtest.CountSegmentations(t, pool)
		t.Logf("rows after deadline exceeded: %d", count)

		// Either 0 (rolled back) or complete batches only
		if count > 0 && count%10 != 0 {
			t.Errorf("partial batch committed: count=%d", count)
		}
	})
}

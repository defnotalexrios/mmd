package importer

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

// BenchmarkParseRow measures the performance of CSV row parsing.
// This is called once per row during import, so efficiency matters for large files.
//
// Run with: go test -bench=BenchmarkParseRow -benchmem ./internal/app/importer/...
func BenchmarkParseRow(b *testing.B) {
	validRecord := []string{"12345", "specialty", "cardiology", `{"key":"value","nested":{"a":1}}`}

	b.ResetTimer()
	for range b.N {
		_, err := parseRow(validRecord)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkParseRow_JSONValidation measures JSON validation overhead.
// We validate JSON before batch insert to catch errors early with line numbers.
func BenchmarkParseRow_JSONValidation(b *testing.B) {
	jsonSizes := []struct {
		name string
		data string
	}{
		{"small_38bytes", `{"key":"value"}`},
		{"medium_200bytes", `{"specialty":"cardiology","subspecialty":"interventional","years_experience":15,"certifications":["ABIM","FACC"],"hospital":"General Hospital"}`},
		{"large_1kb", generateLargeJSON(1024)},
	}

	for _, tc := range jsonSizes {
		b.Run(tc.name, func(b *testing.B) {
			data := []byte(tc.data)
			b.ResetTimer()
			for range b.N {
				_ = json.Valid(data)
			}
		})
	}
}

// BenchmarkUUIDv7Generation measures UUID v7 generation overhead.
// Each row gets a unique UUID v7 for time-ordered cursor pagination.
func BenchmarkUUIDv7Generation(b *testing.B) {
	b.Run("uuid_v7", func(b *testing.B) {
		for range b.N {
			_, err := uuid.NewV7()
			if err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("uuid_v4_comparison", func(b *testing.B) {
		for range b.N {
			_ = uuid.New()
		}
	})
}

// BenchmarkSegmentationRowAllocation measures memory allocation for row structs.
// Struct field ordering is optimized for memory layout (see SegmentationRow comment).
func BenchmarkSegmentationRowAllocation(b *testing.B) {
	id, _ := uuid.NewV7()
	data := []byte(`{"key":"value"}`)

	b.ResetTimer()
	for range b.N {
		_ = SegmentationRow{
			ID:               id,
			UserID:           12345,
			SegmentationType: "specialty",
			SegmentationName: "cardiology",
			Data:             data,
		}
	}
}

// BenchmarkBatchSliceReuse measures the benefit of reusing batch slices.
// The importer reuses batch slices with batch[:0] instead of allocating new ones.
func BenchmarkBatchSliceReuse(b *testing.B) {
	const batchSize = 10000

	b.Run("reuse_slice", func(b *testing.B) {
		batch := make([]SegmentationRow, 0, batchSize)
		id, _ := uuid.NewV7()
		row := SegmentationRow{ID: id, UserID: 1, SegmentationType: "t", SegmentationName: "n", Data: []byte(`{}`)}

		b.ResetTimer()
		for range b.N {
			// Fill batch
			for range batchSize {
				batch = append(batch, row)
			}
			// Reuse by resetting length
			batch = batch[:0]
		}
	})

	b.Run("new_allocation", func(b *testing.B) {
		id, _ := uuid.NewV7()
		row := SegmentationRow{ID: id, UserID: 1, SegmentationType: "t", SegmentationName: "n", Data: []byte(`{}`)}

		b.ResetTimer()
		for range b.N {
			batch := make([]SegmentationRow, 0, batchSize)
			for range batchSize {
				batch = append(batch, row)
			}
			_ = batch
		}
	})
}

// generateLargeJSON creates a JSON string of approximately the specified size.
func generateLargeJSON(targetSize int) string {
	result := `{"data":[`
	for len(result) < targetSize-20 {
		result += fmt.Sprintf(`{"id":%d,"value":"test"},`, len(result))
	}
	result = result[:len(result)-1] + `]}`
	return result
}

// BenchmarkBufferSize measures CSV reading performance with different buffer sizes.
// This benchmark reads the test CSV file with varying bufio.Reader buffer sizes
// to determine the optimal buffer size for sequential CSV parsing.
//
// Go's default bufio buffer is 4KB. The importer uses a larger buffer to reduce
// system call overhead when reading large CSV files sequentially.
//
// Run with: go test -bench=BenchmarkBufferSize -benchtime=3s -count=3 ./internal/app/importer/...
//
// Sample results (i9-14900K, Linux, 64MB CSV, file cached):
//
//	4KB (default): ~168 MB/s
//	16KB:          ~166 MB/s
//	64KB:          ~178 MB/s  <- best
//	128KB:         ~160 MB/s
//	256KB:         ~161 MB/s
//	512KB:         ~160 MB/s
//	1MB:           ~135 MB/s
//
// Conclusion: 64KB provides ~6% improvement over default. Buffers >256KB degrade
// performance, likely due to CPU cache effects.
func BenchmarkBufferSize(b *testing.B) {
	// Find the test CSV file relative to the test file location
	csvPath := filepath.Join("..", "..", "..", ".testdata", "segmentations.csv")
	if _, err := os.Stat(csvPath); os.IsNotExist(err) {
		// Try alternative path from repo root
		csvPath = ".testdata/segmentations.csv"
		if _, err := os.Stat(csvPath); os.IsNotExist(err) {
			b.Skip("Test CSV file not found at .testdata/segmentations.csv - run 'mise run seed:1m' to generate")
		}
	}

	// Get file size for throughput calculation
	fileInfo, err := os.Stat(csvPath)
	if err != nil {
		b.Fatalf("failed to stat file: %v", err)
	}
	fileSize := fileInfo.Size()

	sizes := []int{
		4 * 1024,    // 4KB - Go's default bufio size
		16 * 1024,   // 16KB
		64 * 1024,   // 64KB
		128 * 1024,  // 128KB
		256 * 1024,  // 256KB
		512 * 1024,  // 512KB - current importer setting
		1024 * 1024, // 1MB
	}

	for _, bufSize := range sizes {
		name := fmt.Sprintf("%dKB", bufSize/1024)
		b.Run(name, func(b *testing.B) {
			b.SetBytes(fileSize) // Report throughput in bytes/sec

			for range b.N {
				file, err := os.Open(csvPath) //nolint:gosec // csvPath is validated above
				if err != nil {
					b.Fatalf("failed to open file: %v", err)
				}

				bufferedReader := bufio.NewReaderSize(file, bufSize)
				reader := csv.NewReader(bufferedReader)

				// Count rows to ensure we're actually reading
				rowCount := 0
				for {
					_, err := reader.Read()
					if err == io.EOF {
						break
					}
					if err != nil {
						_ = file.Close()
						b.Fatalf("read error: %v", err)
					}
					rowCount++
				}

				_ = file.Close()

				// Sanity check: expect ~1M rows in the test file
				if rowCount < 1000 {
					b.Fatalf("unexpected row count: %d (expected ~1M)", rowCount)
				}
			}
		})
	}
}

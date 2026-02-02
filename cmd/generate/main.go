// Package main generates test CSV data for the segmentation import system.
//
// The generator produces CSV files with random segmentation data. On interruption
// (SIGINT/SIGTERM), the generator stops gracefully but leaves the partial CSV file
// in place. This intentional design decision preserves generated data for debugging,
// analysis of partial imports, or resuming with --offset flag (if implemented).
// Users should manually remove partial files if complete regeneration is required.
//
// Usage:
//
//	go run cmd/generate/main.go -rows 1000000 -output data.csv
package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"math/rand"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/alexrios/memed/internal/domain/entities"
	"github.com/alexrios/memed/internal/extensions/otel"
)

// Constants for data generation ranges.
const (
	defaultRows            = 10000000
	userIDRange            = 100000
	maxExperienceYears     = 30
	maxCertificationNum    = 10000
	maxQuantity            = 500
	progressReportInterval = 1000000
)

var (
	specialties = []string{"Ortopedia", "Cardiologia", "Dermatologia", "Neurologia", "Pediatria", "Ginecologia", "Oftalmologia", "Psiquiatria", "Endocrinologia", "Pneumologia"}
	drugs       = []string{"Alopáticos", "Genéricos", "Similares", "Homeopáticos", "Fitoterápicos", "Suplementos", "Analgésicos", "Antibióticos", "Anti-inflamatórios", "Antidepressivos"}
	patients    = []string{"0 to 10 years", "10 to 18 years", "18 to 30 years", "30 to 45 years", "45 to 60 years", "60 to 75 years", "75+ years"}
)

func main() {
	// Set up structured logging
	_ = otel.SetupLogger(otel.LoggerConfig{})

	if err := run(); err != nil {
		slog.Error("generation failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	rows := flag.Int("rows", defaultRows, "number of rows to generate")
	output := flag.String("output", "segmentations.csv", "output file")
	flag.Parse()

	// Set up signal handling for graceful interruption
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	start := time.Now()

	file, err := os.Create(*output)
	if err != nil {
		return fmt.Errorf("creating file: %w", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			slog.Error("failed to close file", "error", err)
		}
	}()

	writer := csv.NewWriter(file)
	defer func() {
		writer.Flush()
		if err := writer.Error(); err != nil {
			slog.Error("failed to flush CSV writer", "error", err)
		}
	}()

	// Write header
	if err := writer.Write([]string{"user_id", "segmentation_type", "segmentation_name", "data"}); err != nil {
		return fmt.Errorf("writing CSV header: %w", err)
	}

	//nolint:gosec // G404: math/rand is acceptable for test data generation
	r := rand.New(rand.NewSource(time.Now().UnixNano()))

	for i := range *rows {
		// Check for interruption
		select {
		case <-ctx.Done():
			slog.Warn("generation interrupted by signal", "rows_generated", i)
			return ctx.Err()
		default:
		}

		userID := r.Intn(userIDRange) + 1
		segType, segName, data := generateSegmentation(r)

		if err := writer.Write([]string{
			strconv.Itoa(userID),
			segType,
			segName,
			data,
		}); err != nil {
			return fmt.Errorf("writing CSV row %d: %w", i, err)
		}

		if i > 0 && i%progressReportInterval == 0 {
			elapsed := time.Since(start)
			rate := float64(i) / elapsed.Seconds()
			fmt.Printf("\rGenerated: %d rows | Rate: %.0f rows/sec", i, rate)
		}
	}

	fmt.Println() // Clear progress line
	slog.Info("generation complete", "rows", *rows, "duration", time.Since(start))
	return nil
}

func generateSegmentation(r *rand.Rand) (string, string, string) {
	segType := r.Intn(3)

	switch segType {
	case 0:
		name := specialties[r.Intn(len(specialties))]
		data := mustMarshalJSON(map[string]any{
			"experience_years": r.Intn(maxExperienceYears) + 1,
			"certification":    fmt.Sprintf("CRM%d", r.Intn(maxCertificationNum)),
		})
		return string(entities.SegTypeSpecialty), name, data
	case 1:
		name := drugs[r.Intn(len(drugs))]
		data := mustMarshalJSON(map[string]any{
			"quantity": strconv.Itoa(r.Intn(maxQuantity) + 1),
		})
		return string(entities.SegTypeDrug), name, data
	default:
		name := patients[r.Intn(len(patients))]
		data := mustMarshalJSON(map[string]any{
			"quantity": strconv.Itoa(r.Intn(maxQuantity) + 1),
		})
		return string(entities.SegTypePatient), name, data
	}
}

// mustMarshalJSON marshals v to JSON, panicking on error.
// This is appropriate for simple map literals that cannot fail to marshal.
func mustMarshalJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		// This should never happen for simple maps, but handle gracefully in production
		slog.Error("failed to marshal JSON", "error", err)
		return "{}"
	}
	return string(data)
}

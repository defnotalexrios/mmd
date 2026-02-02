package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alexrios/memed/internal/app/importer"
	"github.com/alexrios/memed/internal/app/importer/config"
	"github.com/alexrios/memed/internal/extensions/otel"
	"github.com/alexrios/memed/internal/gateways/pg"
)

// ErrImportWithErrors is returned when the import completes but some rows had errors.
var ErrImportWithErrors = errors.New("import completed with errors")

func main() {
	// Set up structured logging
	_ = otel.SetupLogger(otel.LoggerConfig{})

	ctx := context.Background()
	if err := run(ctx); err != nil {
		slog.Error("import failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	signalCtx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	// Set up observability (OpenTelemetry)
	otelProvider, err := otel.Setup(signalCtx, otel.Config{
		ServiceName:    cfg.Observability.ServiceName,
		ServiceVersion: cfg.Observability.ServiceVersion,
		Endpoint:       cfg.Observability.Endpoint,
		Enabled:        cfg.Observability.Enabled,
	})
	if err != nil {
		return fmt.Errorf("observability setup: %w", err)
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		if err := otelProvider.Shutdown(shutdownCtx); err != nil {
			slog.Error("otel shutdown error", "error", err)
		}
	}()

	// Set the default logger to export to OTLP when enabled
	slog.SetDefault(otelProvider.Logger)

	pool, err := pg.NewPool(signalCtx, cfg.PoolConfig())
	if err != nil {
		return fmt.Errorf("database setup: %w", err)
	}
	defer pool.Close()

	slog.Info("starting import",
		"path", cfg.Importer.CSVPath,
		"batch_size", cfg.Importer.BatchSize,
		"strict_mode", cfg.Importer.StrictMode,
		"otel_enabled", cfg.Observability.Enabled)

	stats, err := importer.ImportCSV(signalCtx, pool, cfg.Importer.CSVPath, cfg.Importer.BatchSize, cfg.Importer.StrictMode, cfg.Resilience)
	if err != nil {
		return fmt.Errorf("importing csv: %w", err)
	}

	// Calculate rate with protection against division by zero
	var rate float64
	if stats.Duration > 0 {
		rate = float64(stats.ImportedRows) / stats.Duration.Seconds()
	}

	slog.Info("import complete",
		"total_rows", stats.TotalRows,
		"imported_rows", stats.ImportedRows,
		"errors", stats.ErrorCount,
		"duration", stats.Duration,
		"rate", rate)

	if stats.ErrorCount > 0 {
		return fmt.Errorf("%w: %d rows failed", ErrImportWithErrors, stats.ErrorCount)
	}
	return nil
}

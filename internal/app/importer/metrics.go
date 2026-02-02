package importer

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const instrumentationName = "github.com/alexrios/memed/internal/app/importer"

// ImportMetrics holds the metrics instruments for CSV import operations.
type ImportMetrics struct {
	rowsImported    metric.Int64Counter
	rowsErrored     metric.Int64Counter
	batchesTotal    metric.Int64Counter
	retriesTotal    metric.Int64Counter
	importDuration  metric.Float64Histogram
	csvReadDuration metric.Float64Histogram
	copyDuration    metric.Float64Histogram
}

// NewImportMetrics creates new importer metrics instruments.
func NewImportMetrics() (*ImportMetrics, error) {
	meter := otel.Meter(instrumentationName)

	rowsImported, err := meter.Int64Counter(
		"import.rows.imported",
		metric.WithDescription("Total number of rows successfully imported"),
		metric.WithUnit("{row}"),
	)
	if err != nil {
		return nil, err
	}

	rowsErrored, err := meter.Int64Counter(
		"import.rows.errored",
		metric.WithDescription("Total number of rows that failed to import"),
		metric.WithUnit("{row}"),
	)
	if err != nil {
		return nil, err
	}

	batchesTotal, err := meter.Int64Counter(
		"import.batches.total",
		metric.WithDescription("Total number of batches processed"),
		metric.WithUnit("{batch}"),
	)
	if err != nil {
		return nil, err
	}

	retriesTotal, err := meter.Int64Counter(
		"import.retries.total",
		metric.WithDescription("Total number of retry attempts"),
		metric.WithUnit("{retry}"),
	)
	if err != nil {
		return nil, err
	}

	importDuration, err := meter.Float64Histogram(
		"import.duration",
		metric.WithDescription("Total import duration in seconds"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(1, 5, 10, 30, 60, 120, 300, 600),
	)
	if err != nil {
		return nil, err
	}

	csvReadDuration, err := meter.Float64Histogram(
		"import.csv_read.duration",
		metric.WithDescription("Time spent reading and parsing CSV rows"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5),
	)
	if err != nil {
		return nil, err
	}

	copyDuration, err := meter.Float64Histogram(
		"import.copy.duration",
		metric.WithDescription("Time spent in PostgreSQL COPY operations"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10),
	)
	if err != nil {
		return nil, err
	}

	return &ImportMetrics{
		rowsImported:    rowsImported,
		rowsErrored:     rowsErrored,
		batchesTotal:    batchesTotal,
		retriesTotal:    retriesTotal,
		importDuration:  importDuration,
		csvReadDuration: csvReadDuration,
		copyDuration:    copyDuration,
	}, nil
}

// RecordBatch records a completed batch operation.
func (m *ImportMetrics) RecordBatch(ctx context.Context, rowCount int64, success bool) {
	attrs := []attribute.KeyValue{
		attribute.Bool("success", success),
	}
	m.batchesTotal.Add(ctx, 1, metric.WithAttributes(attrs...))
	if success {
		m.rowsImported.Add(ctx, rowCount, metric.WithAttributes(attrs...))
	}
}

// RecordError records a row error (parse failure, validation error, etc.).
func (m *ImportMetrics) RecordError(ctx context.Context, errorType string) {
	attrs := []attribute.KeyValue{
		attribute.String("error_type", errorType),
	}
	m.rowsErrored.Add(ctx, 1, metric.WithAttributes(attrs...))
}

// RecordRetry records a retry attempt.
func (m *ImportMetrics) RecordRetry(ctx context.Context) {
	m.retriesTotal.Add(ctx, 1)
}

// RecordImportComplete records the completion of a full import operation.
// Row counts are tracked separately by rowsImported and rowsErrored counters.
func (m *ImportMetrics) RecordImportComplete(ctx context.Context, durationSeconds float64, success bool) {
	attrs := []attribute.KeyValue{
		attribute.Bool("success", success),
	}
	m.importDuration.Record(ctx, durationSeconds, metric.WithAttributes(attrs...))
}

// RecordCSVReadDuration records the time spent reading and parsing CSV data.
func (m *ImportMetrics) RecordCSVReadDuration(ctx context.Context, durationSeconds float64) {
	m.csvReadDuration.Record(ctx, durationSeconds)
}

// RecordCopyDuration records the time spent in PostgreSQL COPY operations.
func (m *ImportMetrics) RecordCopyDuration(ctx context.Context, durationSeconds float64) {
	m.copyDuration.Record(ctx, durationSeconds)
}

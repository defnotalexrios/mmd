package segmentation

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const instrumentationName = "github.com/alexrios/memed/internal/domain/segmentation"

// BusinessMetrics holds business-level metrics instruments.
// These metrics track domain-specific events useful for understanding
// user behavior and API usage patterns.
type BusinessMetrics struct {
	segmentationsReturned metric.Int64Counter
	queriesByType         metric.Int64Counter
	cacheOperations       metric.Int64Counter
}

// NewBusinessMetrics creates new business metrics instruments.
func NewBusinessMetrics() (*BusinessMetrics, error) {
	meter := otel.Meter(instrumentationName)

	segmentationsReturned, err := meter.Int64Counter(
		"business.segmentations.returned",
		metric.WithDescription("Total number of segmentation items returned by the API"),
		metric.WithUnit("{item}"),
	)
	if err != nil {
		return nil, err
	}

	queriesByType, err := meter.Int64Counter(
		"business.queries.by_type",
		metric.WithDescription("Number of queries by segmentation type"),
		metric.WithUnit("{query}"),
	)
	if err != nil {
		return nil, err
	}

	cacheOperations, err := meter.Int64Counter(
		"business.cache.operations",
		metric.WithDescription("Cache hit/miss operations for segmentation queries"),
		metric.WithUnit("{operation}"),
	)
	if err != nil {
		return nil, err
	}

	return &BusinessMetrics{
		segmentationsReturned: segmentationsReturned,
		queriesByType:         queriesByType,
		cacheOperations:       cacheOperations,
	}, nil
}

// RecordSegmentations records the count of segmentations returned in a query.
// Call this after successfully fetching data to track volume patterns.
// Note: userID is intentionally NOT included as a metric attribute to avoid
// cardinality explosion. Use logs or traces for per-user analysis.
func (m *BusinessMetrics) RecordSegmentations(ctx context.Context, userID int32, specialties, drugs, patients int) {
	if m == nil {
		return
	}

	// Note: user.id is excluded from metrics to prevent cardinality explosion
	// With 100K users, adding user.id would create 100K unique metric series,
	// which can crash Prometheus or incur massive costs in cloud monitoring.
	// Use logs or traces for per-user analysis.

	if specialties > 0 {
		attrs := []attribute.KeyValue{attribute.String("segmentation.type", "specialty")}
		m.segmentationsReturned.Add(ctx, int64(specialties), metric.WithAttributes(attrs...))
		m.queriesByType.Add(ctx, 1, metric.WithAttributes(attrs...))
	}

	if drugs > 0 {
		attrs := []attribute.KeyValue{attribute.String("segmentation.type", "drug")}
		m.segmentationsReturned.Add(ctx, int64(drugs), metric.WithAttributes(attrs...))
		m.queriesByType.Add(ctx, 1, metric.WithAttributes(attrs...))
	}

	if patients > 0 {
		attrs := []attribute.KeyValue{attribute.String("segmentation.type", "patient")}
		m.segmentationsReturned.Add(ctx, int64(patients), metric.WithAttributes(attrs...))
		m.queriesByType.Add(ctx, 1, metric.WithAttributes(attrs...))
	}
}

// RecordEmptyQuery records when a query returns no results.
// Useful for detecting users without segmentations or potential data issues.
// Note: userID is intentionally NOT included as a metric attribute to avoid
// cardinality explosion.
func (m *BusinessMetrics) RecordEmptyQuery(ctx context.Context, userID int32) {
	if m == nil {
		return
	}

	// user.id excluded from metrics - see RecordSegmentations for rationale
	_ = userID // available for logging if needed

	attrs := []attribute.KeyValue{
		attribute.String("segmentation.type", "none"),
	}

	m.queriesByType.Add(ctx, 1, metric.WithAttributes(attrs...))
}

// RecordCacheHit records a cache hit for segmentation queries.
// Note: userID is intentionally NOT included as a metric attribute to avoid
// cardinality explosion.
func (m *BusinessMetrics) RecordCacheHit(ctx context.Context) {
	if m == nil {
		return
	}

	attrs := []attribute.KeyValue{
		attribute.String("cache.result", "hit"),
	}

	m.cacheOperations.Add(ctx, 1, metric.WithAttributes(attrs...))
}

// RecordCacheMiss records a cache miss for segmentation queries.
// Note: userID is intentionally NOT included as a metric attribute to avoid
// cardinality explosion.
func (m *BusinessMetrics) RecordCacheMiss(ctx context.Context) {
	if m == nil {
		return
	}

	attrs := []attribute.KeyValue{
		attribute.String("cache.result", "miss"),
	}

	m.cacheOperations.Add(ctx, 1, metric.WithAttributes(attrs...))
}

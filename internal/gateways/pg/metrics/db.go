// Package metrics provides OpenTelemetry metrics instrumentation for database operations.
package metrics

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const instrumentationName = "github.com/alexrios/memed/internal/gateways/pg/metrics"

// DBMetrics holds the metrics instruments for database operations.
type DBMetrics struct {
	meter               metric.Meter
	queryDuration       metric.Float64Histogram
	queryCounter        metric.Int64Counter
	connectionPool      metric.Int64ObservableGauge
	circuitBreakerGauge metric.Int64ObservableGauge
	cbStatus            CircuitBreakerFunc
}

// PoolStats holds connection pool statistics.
type PoolStats struct {
	TotalConns    int32
	IdleConns     int32
	AcquiredConns int32
}

// PoolStatsFunc is a function that returns current pool statistics.
type PoolStatsFunc func() PoolStats

// CircuitBreakerFunc is a function that returns whether the circuit breaker is open.
type CircuitBreakerFunc func() bool

// NewDBMetrics creates new database metrics instruments.
// The cbStatus callback can be nil if circuit breaker metrics are not yet available;
// use RegisterCircuitBreaker to set it later.
func NewDBMetrics(poolStats PoolStatsFunc, cbStatus CircuitBreakerFunc) (*DBMetrics, error) {
	meter := otel.Meter(instrumentationName)

	queryDuration, err := meter.Float64Histogram(
		"db.query.duration",
		metric.WithDescription("Database query duration in seconds"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5),
	)
	if err != nil {
		return nil, err
	}

	queryCounter, err := meter.Int64Counter(
		"db.query.total",
		metric.WithDescription("Total number of database queries"),
		metric.WithUnit("{query}"),
	)
	if err != nil {
		return nil, err
	}

	// Connection pool gauge
	connectionPool, err := meter.Int64ObservableGauge(
		"db.pool.connections",
		metric.WithDescription("Number of database connections by state"),
		metric.WithUnit("{connection}"),
	)
	if err != nil {
		return nil, err
	}

	// Circuit breaker gauge
	circuitBreakerGauge, err := meter.Int64ObservableGauge(
		"db.circuit_breaker.state",
		metric.WithDescription("Circuit breaker state (0=closed, 1=open)"),
		metric.WithUnit("{state}"),
	)
	if err != nil {
		return nil, err
	}

	dbMetrics := &DBMetrics{
		meter:               meter,
		queryDuration:       queryDuration,
		queryCounter:        queryCounter,
		connectionPool:      connectionPool,
		circuitBreakerGauge: circuitBreakerGauge,
		cbStatus:            cbStatus,
	}

	// Register callback for connection pool metrics
	_, err = meter.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		if poolStats != nil {
			stat := poolStats()
			o.ObserveInt64(connectionPool, int64(stat.TotalConns),
				metric.WithAttributes(attribute.String("state", "total")))
			o.ObserveInt64(connectionPool, int64(stat.IdleConns),
				metric.WithAttributes(attribute.String("state", "idle")))
			o.ObserveInt64(connectionPool, int64(stat.AcquiredConns),
				metric.WithAttributes(attribute.String("state", "acquired")))
		}

		if dbMetrics.cbStatus != nil {
			state := int64(0)
			if dbMetrics.cbStatus() {
				state = 1
			}
			o.ObserveInt64(circuitBreakerGauge, state)
		}
		return nil
	}, connectionPool, circuitBreakerGauge)
	if err != nil {
		return nil, err
	}

	return dbMetrics, nil
}

// RegisterCircuitBreaker sets the circuit breaker status function.
// This can be called after NewDBMetrics if the circuit breaker is not available at initialization time.
func (m *DBMetrics) RegisterCircuitBreaker(cbStatus CircuitBreakerFunc) {
	m.cbStatus = cbStatus
}

// RecordQuery records a database query execution.
func (m *DBMetrics) RecordQuery(ctx context.Context, operation string, duration float64, success bool) {
	attrs := []attribute.KeyValue{
		attribute.String("db.operation", operation),
		attribute.Bool("db.success", success),
	}
	m.queryCounter.Add(ctx, 1, metric.WithAttributes(attrs...))
	m.queryDuration.Record(ctx, duration, metric.WithAttributes(attrs...))
}

// Package config provides configuration loading for the CSV importer.
package config

import (
	"errors"
	"fmt"
	"time"

	"github.com/ardanlabs/conf/v3"

	"github.com/alexrios/memed/internal/gateways/pg"
)

// Validation errors for importer configuration.
var (
	ErrInvalidBatchSize  = errors.New("batch size must be positive")
	ErrInvalidTimeout    = errors.New("all timeouts must be positive")
	ErrInvalidRetries    = errors.New("max retries must be non-negative")
	ErrEmptyCSVPath      = errors.New("csv path cannot be empty")
	ErrInvalidPoolConfig = errors.New("max connections must be >= min connections")
)

// Config holds all configuration for the CSV importer.
type Config struct {
	Database      DatabaseConfig
	Importer      ImporterConfig
	Resilience    ResilienceConfig
	Observability ObservabilityConfig
}

// DatabaseConfig holds database connection configuration.
//
// Default values are tuned for the importer's single-threaded, single-transaction
// architecture. Unlike the API server which handles concurrent requests, the importer
// runs all COPY batches sequentially within one transaction, requiring only one
// database connection throughout its lifecycle.
//
// Pool sizing rationale:
//   - MaxConns=2: One active connection plus one spare for reconnection scenarios
//   - MinConns=1: Only one connection is ever used; avoids wasting PostgreSQL memory
//     (each idle connection consumes ~5-10MB on the server)
//
// Lifetime settings are relaxed since imports can run for extended periods:
//   - MaxConnLifetime=1h: Prevents mid-import disconnects on large datasets
//   - MaxConnIdleTime=30m: Connection is actively used, rarely idle
//   - HealthCheckPeriod=1m: Less frequent checks; connection is actively used
type DatabaseConfig struct {
	URL               string        `conf:"env:DATABASE_URL,default:postgres://memed:memed@localhost:5432/memed?sslmode=disable"`
	MaxConns          int32         `conf:"env:DB_MAX_CONNS,default:2"`
	MinConns          int32         `conf:"env:DB_MIN_CONNS,default:1"`
	MaxConnLifetime   time.Duration `conf:"env:DB_MAX_CONN_LIFETIME,default:1h"`
	MaxConnIdleTime   time.Duration `conf:"env:DB_MAX_CONN_IDLE_TIME,default:30m"`
	HealthCheckPeriod time.Duration `conf:"env:DB_HEALTH_CHECK_PERIOD,default:1m"`
}

// ImporterConfig holds CSV import configuration.
type ImporterConfig struct {
	CSVPath    string `conf:"env:CSV_PATH,default:.testdata/segmentations.csv"`
	BatchSize  int    `conf:"env:BATCH_SIZE,default:10000"`
	StrictMode bool   `conf:"env:STRICT_MODE,default:false"`
}

// ResilienceConfig holds retry configuration for batch operations.
//
// The importer uses retry-only resilience (no circuit breaker) because:
//   - Single-threaded execution: Only one operation runs at a time, so there's
//     no concurrent traffic to protect from cascading failures.
//   - Fail-fast semantics: If the database is down, retries exhaust and the import
//     fails immediately—exactly the desired behavior for a batch job.
//   - All-or-nothing transaction: The entire import runs in one transaction, so
//     partial progress isn't possible anyway.
//
// Circuit breakers shine in concurrent request scenarios (like the API server)
// where they prevent thundering herd problems and allow graceful degradation.
// For a sequential batch importer, they add complexity without benefit.
type ResilienceConfig struct {
	QueryTimeout time.Duration `conf:"env:QUERY_TIMEOUT,default:15s"`
	MaxRetries   int           `conf:"env:MAX_RETRIES,default:3"`
	RetryBackoff time.Duration `conf:"env:RETRY_BACKOFF,default:100ms"`
}

// ObservabilityConfig holds OpenTelemetry configuration for metrics and tracing.
type ObservabilityConfig struct {
	Enabled        bool   `conf:"env:OTEL_ENABLED,default:false"`
	Endpoint       string `conf:"env:OTEL_EXPORTER_OTLP_ENDPOINT,default:localhost:4318"`
	ServiceName    string `conf:"env:OTEL_SERVICE_NAME,default:memed-importer"`
	ServiceVersion string `conf:"env:OTEL_SERVICE_VERSION,default:1.0.0"`
}

// Load parses configuration from environment variables and validates it.
func Load() (Config, error) {
	var cfg Config
	_, err := conf.Parse("", &cfg)
	if err != nil {
		return cfg, err
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Validate checks that the configuration is consistent and valid.
func (c *Config) Validate() error {
	// Check CSV path is not empty
	if c.Importer.CSVPath == "" {
		return ErrEmptyCSVPath
	}

	// Check batch size is positive
	if c.Importer.BatchSize <= 0 {
		return fmt.Errorf("%w: got %d", ErrInvalidBatchSize, c.Importer.BatchSize)
	}

	// Check all timeouts are positive
	if c.Resilience.QueryTimeout <= 0 ||
		c.Resilience.RetryBackoff <= 0 ||
		c.Database.MaxConnLifetime <= 0 ||
		c.Database.MaxConnIdleTime <= 0 ||
		c.Database.HealthCheckPeriod <= 0 {
		return ErrInvalidTimeout
	}

	// Check max retries is non-negative
	if c.Resilience.MaxRetries < 0 {
		return fmt.Errorf("%w: got %d", ErrInvalidRetries, c.Resilience.MaxRetries)
	}

	// Check database pool connection limits
	if c.Database.MaxConns < c.Database.MinConns {
		return fmt.Errorf("%w: MaxConns(%d) < MinConns(%d)",
			ErrInvalidPoolConfig,
			c.Database.MaxConns,
			c.Database.MinConns,
		)
	}

	return nil
}

// PoolConfig returns database configuration in pg.PoolConfig format.
func (c *Config) PoolConfig() pg.PoolConfig {
	return pg.PoolConfig{
		URL:               c.Database.URL,
		MaxConns:          c.Database.MaxConns,
		MinConns:          c.Database.MinConns,
		MaxConnLifetime:   c.Database.MaxConnLifetime,
		MaxConnIdleTime:   c.Database.MaxConnIdleTime,
		HealthCheckPeriod: c.Database.HealthCheckPeriod,
	}
}

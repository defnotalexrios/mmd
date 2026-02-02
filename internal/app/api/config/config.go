// Package config provides configuration loading and validation for the API server.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/ardanlabs/conf/v3"

	"github.com/alexrios/memed/internal/gateways/pg"
)

// Validation errors for configuration.
var (
	ErrTimeoutBudgetExceeded = errors.New("timeout budget exceeded: QueryTimeout * (MaxRetries + 1) must be <= RequestTimeout")
	ErrInvalidTimeout        = errors.New("all timeouts must be positive")
	ErrInvalidMaxRetries     = errors.New("MaxRetries must be >= 0")
	ErrInvalidRateLimit      = errors.New("rate limit values must be positive")
	ErrInvalidPoolConns      = errors.New("MaxConns must be >= MinConns")
	ErrInvalidPagination     = errors.New("pagination limits must be positive and DefaultLimit must be <= MaxLimit")
	ErrInvalidFliptConfig    = errors.New("invalid Flipt configuration")
)

// Config holds all configuration for the API server.
type Config struct {
	Database      DatabaseConfig
	Server        ServerConfig
	Pagination    PaginationConfig
	Resilience    ResilienceConfig
	Observability ObservabilityConfig
	Flipt         FliptConfig
	Redis         RedisConfig
}

// FliptConfig holds Flipt feature flag service configuration.
type FliptConfig struct {
	Enabled        bool          `conf:"env:FLIPT_ENABLED,default:false"`
	Addr           string        `conf:"env:FLIPT_ADDR,default:http://localhost:8081"`
	Namespace      string        `conf:"env:FLIPT_NAMESPACE,default:default"`
	UpdateInterval time.Duration `conf:"env:FLIPT_UPDATE_INTERVAL,default:30s"`
}

// RedisConfig holds Redis cache configuration.
type RedisConfig struct {
	Enabled  bool          `conf:"env:REDIS_ENABLED,default:false"`
	Addr     string        `conf:"env:REDIS_ADDR,default:localhost:6379"`
	Password string        `conf:"env:REDIS_PASSWORD"`
	DB       int           `conf:"env:REDIS_DB,default:0"`
	TTL      time.Duration `conf:"env:REDIS_TTL,default:5m"`
}

// ObservabilityConfig holds OpenTelemetry configuration.
type ObservabilityConfig struct {
	Enabled        bool   `conf:"env:OTEL_ENABLED,default:false"`
	Endpoint       string `conf:"env:OTEL_EXPORTER_OTLP_ENDPOINT,default:localhost:4318"`
	ServiceName    string `conf:"env:OTEL_SERVICE_NAME,default:memed-api"`
	ServiceVersion string `conf:"env:OTEL_SERVICE_VERSION,default:1.0.0"`
}

// DatabaseConfig holds database connection configuration.
type DatabaseConfig struct {
	URL               string        `conf:"env:DATABASE_URL,default:postgres://memed:memed@localhost:5432/memed?sslmode=disable"`
	MaxConns          int32         `conf:"env:DB_MAX_CONNS,default:25"`
	MinConns          int32         `conf:"env:DB_MIN_CONNS,default:5"`
	MaxConnLifetime   time.Duration `conf:"env:DB_MAX_CONN_LIFETIME,default:30m"`
	MaxConnIdleTime   time.Duration `conf:"env:DB_MAX_CONN_IDLE_TIME,default:5m"`
	HealthCheckPeriod time.Duration `conf:"env:DB_HEALTH_CHECK_PERIOD,default:30s"`
}

// ServerConfig holds HTTP server configuration.
type ServerConfig struct {
	Host               string        `conf:"env:SERVER_HOST,default:0.0.0.0"`
	Port               string        `conf:"env:SERVER_PORT,default:8080"`
	ReadTimeout        time.Duration `conf:"env:SERVER_READ_TIMEOUT,default:10s"`
	WriteTimeout       time.Duration `conf:"env:SERVER_WRITE_TIMEOUT,default:30s"`
	IdleTimeout        time.Duration `conf:"env:SERVER_IDLE_TIMEOUT,default:60s"`
	RequestTimeout     time.Duration `conf:"env:SERVER_REQUEST_TIMEOUT,default:25s"`
	MaxBodySize        int64         `conf:"env:SERVER_MAX_BODY_SIZE,default:1048576"` // 1MB
	HealthCheckTimeout time.Duration `conf:"env:SERVER_HEALTH_CHECK_TIMEOUT,default:5s"`
	ProfilingEnabled   bool          `conf:"env:SERVER_PROFILING_ENABLED,default:false"` // Enable pprof endpoints
}

// PaginationConfig holds pagination configuration.
type PaginationConfig struct {
	DefaultLimit int32 `conf:"env:PAGINATION_DEFAULT_LIMIT,default:100"`
	MaxLimit     int32 `conf:"env:PAGINATION_MAX_LIMIT,default:2000"`
}

// ResilienceConfig holds retry, circuit breaker, and rate limiting configuration.
type ResilienceConfig struct {
	QueryTimeout     time.Duration `conf:"env:QUERY_TIMEOUT,default:5s"`
	MaxRetries       int           `conf:"env:MAX_RETRIES,default:3"`
	RetryBackoff     time.Duration `conf:"env:RETRY_BACKOFF,default:100ms"`
	CircuitThreshold uint          `conf:"env:CIRCUIT_THRESHOLD,default:5"`
	CircuitTimeout   time.Duration `conf:"env:CIRCUIT_TIMEOUT,default:30s"`
	RateLimitRPS     float64       `conf:"env:RATE_LIMIT_RPS,default:2000"`
	RateLimitBurst   int           `conf:"env:RATE_LIMIT_BURST,default:100"`
	TrustProxy       bool          `conf:"env:TRUST_PROXY,default:false"`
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
	// Check all timeouts are positive (must be checked first before budget calculation)
	if c.Server.ReadTimeout <= 0 ||
		c.Server.WriteTimeout <= 0 ||
		c.Server.IdleTimeout <= 0 ||
		c.Server.RequestTimeout <= 0 ||
		c.Resilience.QueryTimeout <= 0 ||
		c.Resilience.RetryBackoff <= 0 ||
		c.Resilience.CircuitTimeout <= 0 {
		return ErrInvalidTimeout
	}

	// Check MaxRetries is non-negative
	if c.Resilience.MaxRetries < 0 {
		return ErrInvalidMaxRetries
	}

	// Check rate limit values are positive
	if c.Resilience.RateLimitRPS <= 0 || c.Resilience.RateLimitBurst <= 0 {
		return ErrInvalidRateLimit
	}

	// Check database pool connection limits
	if c.Database.MaxConns < c.Database.MinConns {
		return fmt.Errorf("%w: MaxConns(%d) < MinConns(%d)",
			ErrInvalidPoolConns,
			c.Database.MaxConns,
			c.Database.MinConns,
		)
	}

	// Check timeout budget: total retry time must fit within request timeout.
	//
	// Timeout Budget Formula:
	//   TotalQueryTime = QueryTimeout × (MaxRetries + 1)
	//   TotalQueryTime ≤ RequestTimeout
	//
	// The "+1" accounts for the initial attempt plus all retries.
	// Example with defaults (5s timeout, 3 retries, 25s request timeout):
	//   5s × (3 + 1) = 20s ≤ 25s ✓
	//
	// This ensures the worst-case query path (all retries exhausted) completes
	// before the HTTP request timeout, leaving headroom for response processing.
	//
	// Tuning guidance:
	//   - Increase RequestTimeout to allow more retries
	//   - Decrease QueryTimeout for faster failure detection
	//   - Reduce MaxRetries if queries are slow but need quick user feedback
	totalQueryTime := c.Resilience.QueryTimeout * time.Duration(c.Resilience.MaxRetries+1)
	if totalQueryTime > c.Server.RequestTimeout {
		return fmt.Errorf("%w: QueryTimeout(%v) * (MaxRetries(%d) + 1) = %v > RequestTimeout(%v)",
			ErrTimeoutBudgetExceeded,
			c.Resilience.QueryTimeout,
			c.Resilience.MaxRetries,
			totalQueryTime,
			c.Server.RequestTimeout,
		)
	}

	// Check pagination limits are valid
	if c.Pagination.DefaultLimit <= 0 ||
		c.Pagination.MaxLimit <= 0 ||
		c.Pagination.DefaultLimit > c.Pagination.MaxLimit {
		return fmt.Errorf("%w: DefaultLimit(%d) must be positive and <= MaxLimit(%d)",
			ErrInvalidPagination,
			c.Pagination.DefaultLimit,
			c.Pagination.MaxLimit,
		)
	}

	// Check Flipt configuration when enabled
	if c.Flipt.Enabled {
		if c.Flipt.Addr == "" {
			return fmt.Errorf("%w: FLIPT_ADDR required when FLIPT_ENABLED=true", ErrInvalidFliptConfig)
		}
		if _, err := url.Parse(c.Flipt.Addr); err != nil {
			return fmt.Errorf("%w: invalid FLIPT_ADDR %q: %v", ErrInvalidFliptConfig, c.Flipt.Addr, err)
		}
		if c.Flipt.UpdateInterval <= 0 {
			return fmt.Errorf("%w: FLIPT_UPDATE_INTERVAL must be positive", ErrInvalidFliptConfig)
		}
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

// PgResilienceConfig returns resilience configuration in pg.ResilienceConfig format.
func (c *Config) PgResilienceConfig() pg.ResilienceConfig {
	return pg.ResilienceConfig{
		QueryTimeout:     c.Resilience.QueryTimeout,
		MaxRetries:       c.Resilience.MaxRetries,
		RetryBackoff:     c.Resilience.RetryBackoff,
		CircuitThreshold: c.Resilience.CircuitThreshold,
		CircuitTimeout:   c.Resilience.CircuitTimeout,
	}
}

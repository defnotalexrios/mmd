package pg

import "time"

// PoolConfig holds database connection pool configuration.
type PoolConfig struct {
	URL               string
	MaxConns          int32
	MinConns          int32
	MaxConnLifetime   time.Duration
	MaxConnIdleTime   time.Duration
	HealthCheckPeriod time.Duration
}

// ResilienceConfig holds retry and circuit breaker configuration.
type ResilienceConfig struct {
	QueryTimeout     time.Duration
	MaxRetries       int
	RetryBackoff     time.Duration
	CircuitThreshold uint
	CircuitTimeout   time.Duration
}

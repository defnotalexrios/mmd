package config

import (
	"errors"
	"testing"
	"time"
)

func TestLoad_Defaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Database defaults
	if cfg.Database.MaxConns != 25 {
		t.Errorf("Database.MaxConns = %d, expected 25", cfg.Database.MaxConns)
	}
	if cfg.Database.MinConns != 5 {
		t.Errorf("Database.MinConns = %d, expected 5", cfg.Database.MinConns)
	}
	if cfg.Database.MaxConnLifetime != 30*time.Minute {
		t.Errorf("Database.MaxConnLifetime = %v, expected 30m", cfg.Database.MaxConnLifetime)
	}
	if cfg.Database.MaxConnIdleTime != 5*time.Minute {
		t.Errorf("Database.MaxConnIdleTime = %v, expected 5m", cfg.Database.MaxConnIdleTime)
	}
	if cfg.Database.HealthCheckPeriod != 30*time.Second {
		t.Errorf("Database.HealthCheckPeriod = %v, expected 30s", cfg.Database.HealthCheckPeriod)
	}

	// Server defaults
	if cfg.Server.Host != "0.0.0.0" {
		t.Errorf("Server.Host = %s, expected 0.0.0.0", cfg.Server.Host)
	}
	if cfg.Server.Port != "8080" {
		t.Errorf("Server.Port = %s, expected 8080", cfg.Server.Port)
	}
	if cfg.Server.ReadTimeout != 10*time.Second {
		t.Errorf("Server.ReadTimeout = %v, expected 10s", cfg.Server.ReadTimeout)
	}
	if cfg.Server.WriteTimeout != 30*time.Second {
		t.Errorf("Server.WriteTimeout = %v, expected 30s", cfg.Server.WriteTimeout)
	}
	if cfg.Server.IdleTimeout != 60*time.Second {
		t.Errorf("Server.IdleTimeout = %v, expected 60s", cfg.Server.IdleTimeout)
	}
	if cfg.Server.RequestTimeout != 25*time.Second {
		t.Errorf("Server.RequestTimeout = %v, expected 25s", cfg.Server.RequestTimeout)
	}
	if cfg.Server.MaxBodySize != 1048576 {
		t.Errorf("Server.MaxBodySize = %d, expected 1048576", cfg.Server.MaxBodySize)
	}

	// Pagination defaults
	if cfg.Pagination.DefaultLimit != 100 {
		t.Errorf("Pagination.DefaultLimit = %d, expected 100", cfg.Pagination.DefaultLimit)
	}
	if cfg.Pagination.MaxLimit != 2000 {
		t.Errorf("Pagination.MaxLimit = %d, expected 2000", cfg.Pagination.MaxLimit)
	}

	// Resilience defaults
	if cfg.Resilience.QueryTimeout != 5*time.Second {
		t.Errorf("Resilience.QueryTimeout = %v, expected 5s", cfg.Resilience.QueryTimeout)
	}
	if cfg.Resilience.MaxRetries != 3 {
		t.Errorf("Resilience.MaxRetries = %d, expected 3", cfg.Resilience.MaxRetries)
	}
	if cfg.Resilience.RetryBackoff != 100*time.Millisecond {
		t.Errorf("Resilience.RetryBackoff = %v, expected 100ms", cfg.Resilience.RetryBackoff)
	}
	if cfg.Resilience.CircuitThreshold != 5 {
		t.Errorf("Resilience.CircuitThreshold = %d, expected 5", cfg.Resilience.CircuitThreshold)
	}
	if cfg.Resilience.CircuitTimeout != 30*time.Second {
		t.Errorf("Resilience.CircuitTimeout = %v, expected 30s", cfg.Resilience.CircuitTimeout)
	}
	if cfg.Resilience.RateLimitRPS != 2000 {
		t.Errorf("Resilience.RateLimitRPS = %f, expected 2000", cfg.Resilience.RateLimitRPS)
	}
	if cfg.Resilience.RateLimitBurst != 100 {
		t.Errorf("Resilience.RateLimitBurst = %d, expected 100", cfg.Resilience.RateLimitBurst)
	}
}

func TestLoad_EnvOverrides(t *testing.T) {
	t.Setenv("SERVER_PORT", "9090")
	t.Setenv("PAGINATION_MAX_LIMIT", "500")
	// MaxRetries=4 with QueryTimeout=5s gives 5*5=25s which equals RequestTimeout(25s)
	t.Setenv("MAX_RETRIES", "4")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Server.Port != "9090" {
		t.Errorf("Server.Port = %s, expected 9090", cfg.Server.Port)
	}
	if cfg.Pagination.MaxLimit != 500 {
		t.Errorf("Pagination.MaxLimit = %d, expected 500", cfg.Pagination.MaxLimit)
	}
	if cfg.Resilience.MaxRetries != 4 {
		t.Errorf("Resilience.MaxRetries = %d, expected 4", cfg.Resilience.MaxRetries)
	}
}

func TestConfig_PoolConfig(t *testing.T) {
	cfg := Config{
		Database: DatabaseConfig{
			URL:               "postgres://test:test@localhost/test",
			MaxConns:          10,
			MinConns:          2,
			MaxConnLifetime:   1 * time.Hour,
			MaxConnIdleTime:   10 * time.Minute,
			HealthCheckPeriod: 1 * time.Minute,
		},
	}

	poolCfg := cfg.PoolConfig()

	if poolCfg.URL != cfg.Database.URL {
		t.Errorf("PoolConfig.URL = %s, expected %s", poolCfg.URL, cfg.Database.URL)
	}
	if poolCfg.MaxConns != cfg.Database.MaxConns {
		t.Errorf("PoolConfig.MaxConns = %d, expected %d", poolCfg.MaxConns, cfg.Database.MaxConns)
	}
	if poolCfg.MinConns != cfg.Database.MinConns {
		t.Errorf("PoolConfig.MinConns = %d, expected %d", poolCfg.MinConns, cfg.Database.MinConns)
	}
}

func TestConfig_PgResilienceConfig(t *testing.T) {
	cfg := Config{
		Resilience: ResilienceConfig{
			QueryTimeout:     5 * time.Second,
			MaxRetries:       2,
			RetryBackoff:     50 * time.Millisecond,
			CircuitThreshold: 3,
			CircuitTimeout:   10 * time.Second,
			RateLimitRPS:     500,
			RateLimitBurst:   50,
		},
	}

	pgCfg := cfg.PgResilienceConfig()

	if pgCfg.QueryTimeout != cfg.Resilience.QueryTimeout {
		t.Errorf("PgResilienceConfig.QueryTimeout = %v, expected %v", pgCfg.QueryTimeout, cfg.Resilience.QueryTimeout)
	}
	if pgCfg.MaxRetries != cfg.Resilience.MaxRetries {
		t.Errorf("PgResilienceConfig.MaxRetries = %d, expected %d", pgCfg.MaxRetries, cfg.Resilience.MaxRetries)
	}
	if pgCfg.CircuitThreshold != cfg.Resilience.CircuitThreshold {
		t.Errorf("PgResilienceConfig.CircuitThreshold = %d, expected %d", pgCfg.CircuitThreshold, cfg.Resilience.CircuitThreshold)
	}
}

func TestConfig_Validate_ValidConfig(t *testing.T) {
	cfg := validConfig()

	err := cfg.Validate()
	if err != nil {
		t.Errorf("Validate() error = %v, expected nil", err)
	}
}

func TestConfig_Validate_TimeoutBudgetExceeded(t *testing.T) {
	cfg := validConfig()
	// QueryTimeout(15s) * (MaxRetries(3) + 1) = 60s > RequestTimeout(25s)
	cfg.Resilience.QueryTimeout = 15 * time.Second
	cfg.Resilience.MaxRetries = 3
	cfg.Server.RequestTimeout = 25 * time.Second

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, expected ErrTimeoutBudgetExceeded")
	}
	if !errors.Is(err, ErrTimeoutBudgetExceeded) {
		t.Errorf("Validate() error = %v, expected ErrTimeoutBudgetExceeded", err)
	}
}

func TestConfig_Validate_TimeoutBudgetEdgeCase(t *testing.T) {
	cfg := validConfig()
	// QueryTimeout(5s) * (MaxRetries(4) + 1) = 25s == RequestTimeout(25s) - should pass
	cfg.Resilience.QueryTimeout = 5 * time.Second
	cfg.Resilience.MaxRetries = 4
	cfg.Server.RequestTimeout = 25 * time.Second

	err := cfg.Validate()
	if err != nil {
		t.Errorf("Validate() error = %v, expected nil (edge case: equal is valid)", err)
	}
}

func TestConfig_Validate_NegativeTimeout(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"ReadTimeout", func(c *Config) { c.Server.ReadTimeout = -1 * time.Second }},
		{"WriteTimeout", func(c *Config) { c.Server.WriteTimeout = 0 }},
		{"IdleTimeout", func(c *Config) { c.Server.IdleTimeout = -1 * time.Second }},
		{"RequestTimeout", func(c *Config) { c.Server.RequestTimeout = 0 }},
		{"QueryTimeout", func(c *Config) { c.Resilience.QueryTimeout = -1 * time.Second }},
		{"RetryBackoff", func(c *Config) { c.Resilience.RetryBackoff = 0 }},
		{"CircuitTimeout", func(c *Config) { c.Resilience.CircuitTimeout = -1 * time.Second }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			tt.mutate(&cfg)

			err := cfg.Validate()
			if err == nil {
				t.Fatal("Validate() error = nil, expected ErrInvalidTimeout")
			}
			if !errors.Is(err, ErrInvalidTimeout) {
				t.Errorf("Validate() error = %v, expected ErrInvalidTimeout", err)
			}
		})
	}
}

func TestConfig_Validate_NegativeMaxRetries(t *testing.T) {
	cfg := validConfig()
	cfg.Resilience.MaxRetries = -1

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, expected ErrInvalidMaxRetries")
	}
	if !errors.Is(err, ErrInvalidMaxRetries) {
		t.Errorf("Validate() error = %v, expected ErrInvalidMaxRetries", err)
	}
}

func TestConfig_Validate_ZeroMaxRetries(t *testing.T) {
	cfg := validConfig()
	cfg.Resilience.MaxRetries = 0

	err := cfg.Validate()
	if err != nil {
		t.Errorf("Validate() error = %v, expected nil (zero retries is valid)", err)
	}
}

func TestConfig_Validate_InvalidRateLimit(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"RateLimitRPS zero", func(c *Config) { c.Resilience.RateLimitRPS = 0 }},
		{"RateLimitRPS negative", func(c *Config) { c.Resilience.RateLimitRPS = -1 }},
		{"RateLimitBurst zero", func(c *Config) { c.Resilience.RateLimitBurst = 0 }},
		{"RateLimitBurst negative", func(c *Config) { c.Resilience.RateLimitBurst = -1 }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			tt.mutate(&cfg)

			err := cfg.Validate()
			if err == nil {
				t.Fatal("Validate() error = nil, expected ErrInvalidRateLimit")
			}
			if !errors.Is(err, ErrInvalidRateLimit) {
				t.Errorf("Validate() error = %v, expected ErrInvalidRateLimit", err)
			}
		})
	}
}

func TestLoad_ValidationFailure(t *testing.T) {
	// Set env vars that will cause validation to fail
	// QueryTimeout(15s) * (MaxRetries(3) + 1) = 60s > RequestTimeout(25s)
	t.Setenv("QUERY_TIMEOUT", "15s")
	t.Setenv("MAX_RETRIES", "3")
	t.Setenv("SERVER_REQUEST_TIMEOUT", "25s")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() error = nil, expected validation error")
	}
	if !errors.Is(err, ErrTimeoutBudgetExceeded) {
		t.Errorf("Load() error = %v, expected ErrTimeoutBudgetExceeded", err)
	}
}

func TestConfig_Validate_InvalidPoolConns(t *testing.T) {
	cfg := validConfig()
	cfg.Database.MaxConns = 5
	cfg.Database.MinConns = 10 // MinConns > MaxConns

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, expected ErrInvalidPoolConns")
	}
	if !errors.Is(err, ErrInvalidPoolConns) {
		t.Errorf("Validate() error = %v, expected ErrInvalidPoolConns", err)
	}
}

func TestConfig_Validate_PoolConnsEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		max     int32
		min     int32
		wantErr bool
	}{
		{"equal_valid", 10, 10, false},
		{"max_greater_valid", 25, 5, false},
		{"max_less_invalid", 5, 10, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			cfg.Database.MaxConns = tt.max
			cfg.Database.MinConns = tt.min

			err := cfg.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// TestConfig_Integration_TimeoutBudgetTable validates various timeout configurations.
// This is a table-driven integration test that documents valid/invalid combinations.
func TestConfig_Integration_TimeoutBudgetTable(t *testing.T) {
	tests := []struct {
		name           string
		queryTimeout   time.Duration
		maxRetries     int
		requestTimeout time.Duration
		wantErr        bool
		description    string
	}{
		{
			name:           "default_config_valid",
			queryTimeout:   5 * time.Second,
			maxRetries:     3,
			requestTimeout: 25 * time.Second,
			wantErr:        false,
			description:    "5s * 4 = 20s <= 25s",
		},
		{
			name:           "exact_boundary_valid",
			queryTimeout:   5 * time.Second,
			maxRetries:     4,
			requestTimeout: 25 * time.Second,
			wantErr:        false,
			description:    "5s * 5 = 25s <= 25s (boundary)",
		},
		{
			name:           "just_over_boundary_invalid",
			queryTimeout:   5 * time.Second,
			maxRetries:     5,
			requestTimeout: 25 * time.Second,
			wantErr:        true,
			description:    "5s * 6 = 30s > 25s",
		},
		{
			name:           "no_retries_valid",
			queryTimeout:   20 * time.Second,
			maxRetries:     0,
			requestTimeout: 25 * time.Second,
			wantErr:        false,
			description:    "20s * 1 = 20s <= 25s",
		},
		{
			name:           "fast_queries_many_retries_valid",
			queryTimeout:   1 * time.Second,
			maxRetries:     10,
			requestTimeout: 15 * time.Second,
			wantErr:        false,
			description:    "1s * 11 = 11s <= 15s",
		},
		{
			name:           "slow_query_no_room_for_retries_invalid",
			queryTimeout:   30 * time.Second,
			maxRetries:     1,
			requestTimeout: 25 * time.Second,
			wantErr:        true,
			description:    "30s * 2 = 60s > 25s",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			cfg.Resilience.QueryTimeout = tt.queryTimeout
			cfg.Resilience.MaxRetries = tt.maxRetries
			cfg.Server.RequestTimeout = tt.requestTimeout

			err := cfg.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() [%s] error = %v, wantErr %v", tt.description, err, tt.wantErr)
			}
		})
	}
}

// TestLoad_Integration_RealEnvVars tests loading config with realistic environment variables.
// This verifies that the configuration system works end-to-end.
func TestLoad_Integration_RealEnvVars(t *testing.T) {
	// Set up a realistic production-like configuration
	t.Setenv("DATABASE_URL", "postgres://prod:secret@db.example.com:5432/memed?sslmode=require")
	t.Setenv("SERVER_PORT", "3000")
	t.Setenv("SERVER_REQUEST_TIMEOUT", "30s")
	t.Setenv("DB_MAX_CONNS", "50")
	t.Setenv("DB_MIN_CONNS", "10")
	t.Setenv("QUERY_TIMEOUT", "3s")
	t.Setenv("MAX_RETRIES", "5")
	t.Setenv("CIRCUIT_THRESHOLD", "3")
	t.Setenv("RATE_LIMIT_RPS", "5000")
	t.Setenv("OTEL_ENABLED", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Verify critical production settings
	if cfg.Server.Port != "3000" {
		t.Errorf("Server.Port = %s, want 3000", cfg.Server.Port)
	}
	if cfg.Database.MaxConns != 50 {
		t.Errorf("Database.MaxConns = %d, want 50", cfg.Database.MaxConns)
	}
	if cfg.Resilience.QueryTimeout != 3*time.Second {
		t.Errorf("Resilience.QueryTimeout = %v, want 3s", cfg.Resilience.QueryTimeout)
	}
	if cfg.Observability.Enabled != true {
		t.Errorf("Observability.Enabled = %v, want true", cfg.Observability.Enabled)
	}

	// Verify timeout budget is valid: 3s * 6 = 18s <= 30s
	totalTime := cfg.Resilience.QueryTimeout * time.Duration(cfg.Resilience.MaxRetries+1)
	if totalTime > cfg.Server.RequestTimeout {
		t.Errorf("timeout budget invalid: %v > %v", totalTime, cfg.Server.RequestTimeout)
	}
}

// validConfig returns a Config with all valid default values for testing.
func validConfig() Config {
	return Config{
		Database: DatabaseConfig{
			URL:               "postgres://test:test@localhost/test",
			MaxConns:          25,
			MinConns:          5,
			MaxConnLifetime:   30 * time.Minute,
			MaxConnIdleTime:   5 * time.Minute,
			HealthCheckPeriod: 30 * time.Second,
		},
		Server: ServerConfig{
			Host:           "0.0.0.0",
			Port:           "8080",
			ReadTimeout:    10 * time.Second,
			WriteTimeout:   30 * time.Second,
			IdleTimeout:    60 * time.Second,
			RequestTimeout: 25 * time.Second,
			MaxBodySize:    1048576,
		},
		Pagination: PaginationConfig{
			DefaultLimit: 100,
			MaxLimit:     2000,
		},
		Resilience: ResilienceConfig{
			QueryTimeout:     5 * time.Second,
			MaxRetries:       3,
			RetryBackoff:     100 * time.Millisecond,
			CircuitThreshold: 5,
			CircuitTimeout:   30 * time.Second,
			RateLimitRPS:     2000,
			RateLimitBurst:   100,
		},
	}
}

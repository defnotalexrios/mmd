package config

import (
	"testing"
	"time"
)

func TestLoad_Defaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Database defaults (tuned for single-threaded importer)
	if cfg.Database.MaxConns != 2 {
		t.Errorf("Database.MaxConns = %d, expected 2", cfg.Database.MaxConns)
	}
	if cfg.Database.MinConns != 1 {
		t.Errorf("Database.MinConns = %d, expected 1", cfg.Database.MinConns)
	}
	if cfg.Database.MaxConnLifetime != 1*time.Hour {
		t.Errorf("Database.MaxConnLifetime = %v, expected 1h", cfg.Database.MaxConnLifetime)
	}
	if cfg.Database.MaxConnIdleTime != 30*time.Minute {
		t.Errorf("Database.MaxConnIdleTime = %v, expected 30m", cfg.Database.MaxConnIdleTime)
	}
	if cfg.Database.HealthCheckPeriod != 1*time.Minute {
		t.Errorf("Database.HealthCheckPeriod = %v, expected 1m", cfg.Database.HealthCheckPeriod)
	}

	// Importer defaults
	if cfg.Importer.CSVPath != ".testdata/segmentations.csv" {
		t.Errorf("Importer.CSVPath = %s, expected .testdata/segmentations.csv", cfg.Importer.CSVPath)
	}
	if cfg.Importer.BatchSize != 10000 {
		t.Errorf("Importer.BatchSize = %d, expected 10000", cfg.Importer.BatchSize)
	}

	// Resilience defaults (retry-only, no circuit breaker)
	if cfg.Resilience.QueryTimeout != 15*time.Second {
		t.Errorf("Resilience.QueryTimeout = %v, expected 15s", cfg.Resilience.QueryTimeout)
	}
	if cfg.Resilience.MaxRetries != 3 {
		t.Errorf("Resilience.MaxRetries = %d, expected 3", cfg.Resilience.MaxRetries)
	}
	if cfg.Resilience.RetryBackoff != 100*time.Millisecond {
		t.Errorf("Resilience.RetryBackoff = %v, expected 100ms", cfg.Resilience.RetryBackoff)
	}
}

func TestLoad_EnvOverrides(t *testing.T) {
	t.Setenv("BATCH_SIZE", "5000")
	t.Setenv("MAX_RETRIES", "5")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Importer.BatchSize != 5000 {
		t.Errorf("Importer.BatchSize = %d, expected 5000", cfg.Importer.BatchSize)
	}
	if cfg.Resilience.MaxRetries != 5 {
		t.Errorf("Resilience.MaxRetries = %d, expected 5", cfg.Resilience.MaxRetries)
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

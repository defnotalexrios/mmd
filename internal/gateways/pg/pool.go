// Package pg provides PostgreSQL database access with connection pooling,
// resilience patterns (retry, circuit breaker), and error sanitization.
package pg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"

	"github.com/jackc/pgx/v5/pgxpool"
)

// credentialsPattern matches URLs with credentials like postgres://user:pass@host
var credentialsPattern = regexp.MustCompile(`://[^:]+:[^@]+@`)

// ErrDatabaseOperation is the base error for sanitized database operation errors.
var ErrDatabaseOperation = errors.New("database operation failed")

// dbError wraps database errors with sanitized messages while preserving the original
// error chain for programmatic access via errors.As.
type dbError struct {
	operation string
	sanitized string
	original  error
}

// Error returns the sanitized error message (credentials redacted).
func (e *dbError) Error() string {
	return fmt.Sprintf("%s: %s: %s", ErrDatabaseOperation.Error(), e.operation, e.sanitized)
}

// Unwrap returns the original error, allowing errors.As to extract specific error types.
func (e *dbError) Unwrap() error {
	return e.original
}

// Is supports errors.Is by matching against ErrDatabaseOperation.
// nolint:err113 // Direct comparison is correct here - this IS the Is() implementation
func (e *dbError) Is(target error) bool {
	return target == ErrDatabaseOperation
}

// RedactCredentials removes credentials from connection strings in error messages.
func RedactCredentials(s string) string {
	return credentialsPattern.ReplaceAllString(s, "://***:***@")
}

// SanitizeDBError returns a sanitized error message, preserving the original error chain.
// The returned error:
// - Shows only sanitized content in .Error() (credentials redacted)
// - Supports errors.Is(err, ErrDatabaseOperation)
// - Supports errors.As(err, &pgErr) to retrieve specific pgx error types
func SanitizeDBError(operation string, err error) error {
	if err == nil {
		return nil
	}
	// Log the original error for debugging (at debug level to avoid accidental exposure)
	slog.Debug("database error", "operation", operation, "error", RedactCredentials(err.Error()))

	return &dbError{
		operation: operation,
		sanitized: RedactCredentials(err.Error()),
		original:  err,
	}
}

func NewPool(ctx context.Context, cfg PoolConfig) (*pgxpool.Pool, error) {
	poolConfig, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, SanitizeDBError("parsing database config", err)
	}

	poolConfig.MaxConns = cfg.MaxConns
	poolConfig.MinConns = cfg.MinConns
	poolConfig.MaxConnLifetime = cfg.MaxConnLifetime
	poolConfig.MaxConnIdleTime = cfg.MaxConnIdleTime
	poolConfig.HealthCheckPeriod = cfg.HealthCheckPeriod

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, SanitizeDBError("connecting to database", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, SanitizeDBError("pinging database", err)
	}

	return pool, nil
}

package pg

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/failsafe-go/failsafe-go"
	"github.com/failsafe-go/failsafe-go/circuitbreaker"
	"github.com/failsafe-go/failsafe-go/retrypolicy"
	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// ResilientExecutor wraps database operations with retry and circuit breaker policies.
type ResilientExecutor[T any] struct {
	executor failsafe.Executor[T]
	cb       circuitbreaker.CircuitBreaker[T]
}

// NewResilientExecutor creates a new executor with retry and circuit breaker policies.
//
// The executor wraps database operations with two resilience patterns:
//
//  1. Retry Policy: Exponential backoff with jitter for transient failures.
//     Retries on: network errors, timeouts, connection resets, PostgreSQL
//     transient errors (serialization_failure, deadlock_detected, lock_not_available,
//     operator intervention 57P0*, connection exceptions 08*).
//
//  2. Circuit Breaker: Fast-fail when the database is unhealthy.
//     Opens after cfg.CircuitThreshold consecutive failures, rejecting requests
//     immediately for cfg.CircuitTimeout before attempting recovery.
//
// Policies execute right-to-left: retry wraps the operation, circuit breaker wraps retry.
// This means the circuit breaker counts retry exhaustion as a single failure.
//
// Configuration parameters:
//   - MaxRetries: Number of retry attempts (default: 3)
//   - RetryBackoff: Initial backoff duration, grows exponentially up to 10s (default: 100ms)
//   - CircuitThreshold: Failures before circuit opens (default: 5)
//   - CircuitTimeout: Duration circuit stays open before half-open (default: 30s)
func NewResilientExecutor[T any](cfg ResilienceConfig) *ResilientExecutor[T] {
	// Retry policy with exponential backoff
	retry := retrypolicy.NewBuilder[T]().
		HandleIf(func(_ T, err error) bool {
			return IsRetryableError(err)
		}).
		WithBackoff(cfg.RetryBackoff, 10*time.Second).
		WithMaxRetries(cfg.MaxRetries).
		WithJitterFactor(0.2).
		OnRetry(func(e failsafe.ExecutionEvent[T]) {
			slog.Warn("retrying database operation",
				"attempt", e.Attempts(),
				"error", e.LastError())
			// Add retry event to span for observability
			if span := trace.SpanFromContext(e.Context()); span != nil {
				span.AddEvent("retry", trace.WithAttributes(
					attribute.Int("attempt", e.Attempts()),
					attribute.String("error", e.LastError().Error()),
				))
			}
		}).
		Build()

	// Circuit breaker for fast-fail when DB is unhealthy
	cb := circuitbreaker.NewBuilder[T]().
		HandleIf(func(_ T, err error) bool {
			return IsRetryableError(err)
		}).
		WithFailureThreshold(cfg.CircuitThreshold).
		WithDelay(cfg.CircuitTimeout).
		OnStateChanged(func(e circuitbreaker.StateChangedEvent) {
			slog.Warn("circuit breaker state changed",
				"from", e.OldState,
				"to", e.NewState)
		}).
		Build()

	// Compose: retry inner, circuit breaker outer (policies execute right-to-left)
	executor := failsafe.With[T](retry, cb)

	return &ResilientExecutor[T]{
		executor: executor,
		cb:       cb,
	}
}

// Execute runs the given function with retry and circuit breaker protection.
func (r *ResilientExecutor[T]) Execute(ctx context.Context, fn func(context.Context) (T, error)) (T, error) {
	return r.executor.WithContext(ctx).Get(func() (T, error) {
		return fn(ctx)
	})
}

// IsOpen returns true if the circuit breaker is open (not accepting requests).
func (r *ResilientExecutor[T]) IsOpen() bool {
	return r.cb.IsOpen()
}

// IsClosed returns true if the circuit breaker is closed (accepting requests normally).
func (r *ResilientExecutor[T]) IsClosed() bool {
	return r.cb.IsClosed()
}

// IsRetryableError determines if an error is transient and should trigger a retry.
func IsRetryableError(err error) bool {
	if err == nil {
		return false
	}

	// Context errors (timeout, cancellation)
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	// Don't retry on context cancellation - client gave up
	if errors.Is(err, context.Canceled) {
		return false
	}

	// Network errors (only check Timeout; Temporary is deprecated)
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}

	// Connection reset/refused
	if errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}

	// pgx connection errors
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// PostgreSQL transient error codes:
		// 40001 - serialization_failure
		// 40P01 - deadlock_detected
		// 55P03 - lock_not_available
		// 57P0* - operator intervention (admin shutdown, crash recovery)
		// 08*   - connection exception class
		switch {
		case pgErr.Code == "40001": // serialization_failure
			return true
		case pgErr.Code == "40P01": // deadlock_detected
			return true
		case pgErr.Code == "55P03": // lock_not_available
			return true
		case strings.HasPrefix(pgErr.Code, "57P0"): // operator intervention
			return true
		case strings.HasPrefix(pgErr.Code, "08"): // connection exception
			return true
		}
		return false
	}

	// pgx connect errors
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		return true
	}

	// Check error message for common transient patterns
	errMsg := err.Error()
	transientPatterns := []string{
		"connection reset",
		"connection refused",
		"broken pipe",
		"no connection",
		"unexpected EOF",
		"i/o timeout",
	}
	for _, pattern := range transientPatterns {
		if strings.Contains(strings.ToLower(errMsg), pattern) {
			return true
		}
	}

	return false
}

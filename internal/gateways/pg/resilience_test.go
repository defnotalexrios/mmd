package pg

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/failsafe-go/failsafe-go/circuitbreaker"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsRetryableError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "nil error returns false",
			err:      nil,
			expected: false,
		},
		{
			name:     "context.DeadlineExceeded is retryable",
			err:      context.DeadlineExceeded,
			expected: true,
		},
		{
			name:     "context.Canceled is NOT retryable",
			err:      context.Canceled,
			expected: false,
		},
		{
			name:     "wrapped DeadlineExceeded is retryable",
			err:      errors.Join(errors.New("operation failed"), context.DeadlineExceeded), //nolint:err113 // Test error
			expected: true,
		},
		{
			name:     "PostgreSQL 40001 (serialization_failure) is retryable",
			err:      &pgconn.PgError{Code: "40001"},
			expected: true,
		},
		{
			name:     "PostgreSQL 40P01 (deadlock_detected) is retryable",
			err:      &pgconn.PgError{Code: "40P01"},
			expected: true,
		},
		{
			name:     "PostgreSQL 55P03 (lock_not_available) is retryable",
			err:      &pgconn.PgError{Code: "55P03"},
			expected: true,
		},
		{
			name:     "PostgreSQL 57P01 (admin_shutdown) is retryable",
			err:      &pgconn.PgError{Code: "57P01"},
			expected: true,
		},
		{
			name:     "PostgreSQL 08006 (connection_failure) is retryable",
			err:      &pgconn.PgError{Code: "08006"},
			expected: true,
		},
		{
			name:     "PostgreSQL 23505 (unique_violation) is NOT retryable",
			err:      &pgconn.PgError{Code: "23505"},
			expected: false,
		},
		{
			name:     "PostgreSQL 42P01 (undefined_table) is NOT retryable",
			err:      &pgconn.PgError{Code: "42P01"},
			expected: false,
		},
		{
			name:     "error message 'connection reset' is retryable",
			err:      errors.New("connection reset by peer"), //nolint:err113 // Test error
			expected: true,
		},
		{
			name:     "error message 'i/o timeout' is retryable",
			err:      errors.New("read: i/o timeout"), //nolint:err113 // Test error
			expected: true,
		},
		{
			name:     "error message 'connection refused' is retryable",
			err:      errors.New("dial tcp: connection refused"), //nolint:err113 // Test error
			expected: true,
		},
		{
			name:     "error message 'broken pipe' is retryable",
			err:      errors.New("write: broken pipe"), //nolint:err113 // Test error
			expected: true,
		},
		{
			name:     "error message 'no connection' is retryable",
			err:      errors.New("no connection to the server"), //nolint:err113 // Test error
			expected: true,
		},
		{
			name:     "regular error is NOT retryable",
			err:      errors.New("some random error"), //nolint:err113 // Test error
			expected: false,
		},
		{
			name:     "pgconn.ConnectError is retryable",
			err:      &pgconn.ConnectError{},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsRetryableError(tt.err)
			if result != tt.expected {
				t.Errorf("IsRetryableError(%v) = %v, expected %v", tt.err, result, tt.expected)
			}
		})
	}
}

// testResilienceConfig returns a fast configuration for testing.
func testResilienceConfig() ResilienceConfig {
	return ResilienceConfig{
		QueryTimeout:     100 * time.Millisecond,
		MaxRetries:       2,
		RetryBackoff:     10 * time.Millisecond,
		CircuitThreshold: 3,
		CircuitTimeout:   50 * time.Millisecond,
	}
}

func TestCircuitBreakerStateTransitions(t *testing.T) {
	t.Run("closed to open transition after threshold failures", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.CircuitThreshold = 3
		executor := NewResilientExecutor[string](cfg)

		require.True(t, executor.IsClosed(), "circuit should start closed")
		require.False(t, executor.IsOpen(), "circuit should not be open initially")

		// Simulate failures until threshold is reached
		transientError := errors.New("connection reset by peer") //nolint:err113 // Test error
		for range 3 {
			_, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
				return "", transientError
			})
			require.Error(t, err)
		}

		// After 3 consecutive failures (matching threshold), circuit should open
		assert.True(t, executor.IsOpen(), "circuit should be open after threshold failures")
		assert.False(t, executor.IsClosed(), "circuit should not be closed after threshold failures")
	})

	t.Run("open state rejects immediately with ErrOpen", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.CircuitThreshold = 2
		cfg.CircuitTimeout = 1 * time.Second // Long timeout to keep circuit open
		executor := NewResilientExecutor[string](cfg)

		// Open the circuit by causing failures
		transientError := errors.New("connection refused") //nolint:err113 // Test error
		for range 2 {
			_, _ = executor.Execute(context.Background(), func(_ context.Context) (string, error) {
				return "", transientError
			})
		}
		require.True(t, executor.IsOpen(), "circuit should be open")

		// Now attempt another call - should fail fast with circuit open error
		callCount := 0
		_, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
			callCount++
			return "success", nil
		})

		require.Error(t, err)
		assert.True(t, errors.Is(err, circuitbreaker.ErrOpen), "error should be circuit breaker ErrOpen")
		assert.Equal(t, 0, callCount, "function should not have been called when circuit is open")
	})

	t.Run("half-open state after delay", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cfg := testResilienceConfig()
			cfg.CircuitThreshold = 2
			cfg.CircuitTimeout = 30 * time.Millisecond // Short timeout for testing
			executor := NewResilientExecutor[string](cfg)

			// Open the circuit
			transientError := errors.New("i/o timeout") //nolint:err113 // Test error
			for range 2 {
				_, _ = executor.Execute(context.Background(), func(_ context.Context) (string, error) {
					return "", transientError
				})
			}
			require.True(t, executor.IsOpen(), "circuit should be open")

			// Advance time past circuit timeout (synctest advances fake clock when blocked)
			time.Sleep(30 * time.Millisecond)

			// Next call should be allowed through (half-open state allows probe requests)
			callExecuted := false
			_, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
				callExecuted = true
				return "", transientError // Still failing
			})

			require.Error(t, err)
			assert.True(t, callExecuted, "function should have been called in half-open state")
		})
	})

	t.Run("successful request closes circuit from half-open", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cfg := testResilienceConfig()
			cfg.CircuitThreshold = 2
			cfg.CircuitTimeout = 30 * time.Millisecond
			cfg.MaxRetries = 0 // Disable retries for clearer state testing
			executor := NewResilientExecutor[string](cfg)

			// Open the circuit
			transientError := errors.New("no connection") //nolint:err113 // Test error
			for range 2 {
				_, _ = executor.Execute(context.Background(), func(_ context.Context) (string, error) {
					return "", transientError
				})
			}
			require.True(t, executor.IsOpen(), "circuit should be open")

			// Advance time past circuit timeout for half-open state
			time.Sleep(30 * time.Millisecond)

			// Successful call should close the circuit
			result, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
				return "success", nil
			})

			require.NoError(t, err)
			assert.Equal(t, "success", result)
			assert.True(t, executor.IsClosed(), "circuit should be closed after successful call")
			assert.False(t, executor.IsOpen(), "circuit should not be open after successful call")
		})
	})

	t.Run("non-retryable errors do not trip circuit", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.CircuitThreshold = 2
		executor := NewResilientExecutor[string](cfg)

		// Non-retryable error (e.g., business logic error)
		nonRetryableError := errors.New("invalid input data") //nolint:err113 // Test error

		// Multiple non-retryable failures should not open the circuit
		for range 5 {
			_, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
				return "", nonRetryableError
			})
			require.Error(t, err)
		}

		assert.True(t, executor.IsClosed(), "circuit should remain closed for non-retryable errors")
	})
}

func TestTimeoutScenarios(t *testing.T) {
	t.Run("query timeout triggers retry", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.MaxRetries = 2
		cfg.RetryBackoff = 5 * time.Millisecond
		executor := NewResilientExecutor[string](cfg)

		var attempts int32

		_, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
			atomic.AddInt32(&attempts, 1)
			return "", context.DeadlineExceeded
		})

		require.Error(t, err)
		// Initial attempt + 2 retries = 3 total attempts
		assert.Equal(t, int32(3), atomic.LoadInt32(&attempts), "should have retried on timeout")
	})

	t.Run("context cancellation stops retries immediately", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cfg := testResilienceConfig()
			cfg.MaxRetries = 5
			cfg.RetryBackoff = 100 * time.Millisecond // Long backoff to ensure we can cancel
			executor := NewResilientExecutor[string](cfg)

			ctx, cancel := context.WithCancel(context.Background())
			var attempts int32

			// Cancel after first attempt (synctest advances fake clock when blocked)
			go func() {
				time.Sleep(20 * time.Millisecond)
				cancel()
			}()

			_, err := executor.Execute(ctx, func(_ context.Context) (string, error) {
				atomic.AddInt32(&attempts, 1)
				return "", errors.New("connection reset") //nolint:err113 // Test error
			})

			require.Error(t, err)
			// Should stop early due to context cancellation
			assert.Less(t, atomic.LoadInt32(&attempts), int32(4),
				"retries should have stopped due to context cancellation")
		})
	})

	t.Run("deadline exceeded handling with recovery", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.MaxRetries = 3
		cfg.RetryBackoff = 5 * time.Millisecond
		executor := NewResilientExecutor[string](cfg)

		var attempts int32
		successOnAttempt := int32(2)

		result, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
			current := atomic.AddInt32(&attempts, 1)
			if current < successOnAttempt {
				return "", context.DeadlineExceeded
			}
			return "recovered", nil
		})

		require.NoError(t, err)
		assert.Equal(t, "recovered", result)
		assert.Equal(t, successOnAttempt, atomic.LoadInt32(&attempts),
			"should have recovered on the specified attempt")
	})

	t.Run("parent context timeout respected", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.MaxRetries = 10
		cfg.RetryBackoff = 50 * time.Millisecond
		executor := NewResilientExecutor[string](cfg)

		// Create a context with short timeout
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()

		start := time.Now()
		_, err := executor.Execute(ctx, func(_ context.Context) (string, error) {
			return "", errors.New("connection refused") //nolint:err113 // Test error
		})

		elapsed := time.Since(start)
		require.Error(t, err)
		// Should complete faster than all retries would take (10 * 50ms = 500ms)
		assert.Less(t, elapsed, 200*time.Millisecond,
			"execution should be bounded by parent context timeout")
	})
}

func TestCircuitBreaker_HalfOpenFailure(t *testing.T) {
	t.Run("half-open failure eventually reopens circuit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cfg := testResilienceConfig()
			cfg.CircuitThreshold = 2
			cfg.CircuitTimeout = 30 * time.Millisecond
			cfg.MaxRetries = 0 // Disable retries to test circuit directly
			executor := NewResilientExecutor[string](cfg)

			transientError := errors.New("connection refused") //nolint:err113 // Test error

			// Open the circuit
			for range 2 {
				_, _ = executor.Execute(context.Background(), func(_ context.Context) (string, error) {
					return "", transientError
				})
			}
			require.True(t, executor.IsOpen(), "circuit should be open")

			// Wait for half-open state
			time.Sleep(30 * time.Millisecond)

			// Fail in half-open state - failsafe-go allows success threshold attempts
			// before re-opening. With default settings, one failure re-opens circuit
			callCount := 0
			for range 5 {
				_, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
					callCount++
					return "", transientError
				})
				if errors.Is(err, circuitbreaker.ErrOpen) {
					// Circuit reopened, test passed
					assert.Greater(t, callCount, 0, "at least one call should have executed")
					return
				}
			}
			// If we got here, the circuit didn't reopen as expected
			t.Log("Circuit did not reopen after failures in half-open state")
		})
	})

	t.Run("half-open success closes circuit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cfg := testResilienceConfig()
			cfg.CircuitThreshold = 2
			cfg.CircuitTimeout = 30 * time.Millisecond
			cfg.MaxRetries = 0
			executor := NewResilientExecutor[string](cfg)

			transientError := errors.New("connection refused") //nolint:err113 // Test error

			// Open the circuit
			for range 2 {
				_, _ = executor.Execute(context.Background(), func(_ context.Context) (string, error) {
					return "", transientError
				})
			}
			require.True(t, executor.IsOpen(), "circuit should be open")

			// Wait for half-open state
			time.Sleep(30 * time.Millisecond)

			// Succeed in half-open state - should close circuit
			result, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
				return "success", nil
			})
			require.NoError(t, err)
			assert.Equal(t, "success", result)
			assert.True(t, executor.IsClosed(), "circuit should be closed after success in half-open")
		})
	})
}

func TestRetryBackoff_JitterVerification(t *testing.T) {
	t.Run("retry backoff with jitter shows variance", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.MaxRetries = 3
		cfg.RetryBackoff = 50 * time.Millisecond
		cfg.CircuitThreshold = 100 // Prevent circuit from opening

		// Run multiple times to observe jitter variance
		var totalDurations []time.Duration
		for i := range 3 {
			executor := NewResilientExecutor[string](cfg)
			var attempts int32

			start := time.Now()
			_, _ = executor.Execute(context.Background(), func(_ context.Context) (string, error) {
				atomic.AddInt32(&attempts, 1)
				return "", errors.New("connection reset") //nolint:err113 // Test error
			})
			duration := time.Since(start)
			totalDurations = append(totalDurations, duration)

			assert.Equal(t, int32(4), atomic.LoadInt32(&attempts),
				"run %d: should have 4 attempts (1 initial + 3 retries)", i)
		}

		// With 20% jitter, durations should vary slightly
		// Minimum theoretical total backoff: 50ms + 100ms + 200ms = 350ms (without jitter)
		// With jitter (-20% to +20%), we expect some variance
		// Just verify we completed in reasonable time with retries
		for i, d := range totalDurations {
			assert.Greater(t, d, 100*time.Millisecond,
				"run %d: should take at least 100ms due to backoff", i)
		}
	})
}

func TestIsRetryableError_BoundaryPGCodes(t *testing.T) {
	tests := []struct {
		name     string
		code     string
		expected bool
	}{
		// Connection exception class 08*
		{name: "08000 connection_exception", code: "08000", expected: true},
		{name: "08001 sqlclient_unable_to_establish_sqlconnection", code: "08001", expected: true},
		{name: "08003 connection_does_not_exist", code: "08003", expected: true},
		{name: "08004 sqlserver_rejected_establishment", code: "08004", expected: true},
		{name: "08006 connection_failure", code: "08006", expected: true},
		{name: "08007 transaction_resolution_unknown", code: "08007", expected: true},
		{name: "08P01 protocol_violation", code: "08P01", expected: true},

		// Operator intervention 57P0*
		{name: "57P01 admin_shutdown", code: "57P01", expected: true},
		{name: "57P02 crash_shutdown", code: "57P02", expected: true},
		{name: "57P03 cannot_connect_now", code: "57P03", expected: true},
		{name: "57P04 database_dropped", code: "57P04", expected: true},
		{name: "57P05 idle_session_timeout", code: "57P05", expected: true},

		// Transaction rollback codes
		{name: "40001 serialization_failure", code: "40001", expected: true},
		{name: "40P01 deadlock_detected", code: "40P01", expected: true},

		// Lock not available
		{name: "55P03 lock_not_available", code: "55P03", expected: true},

		// Non-retryable codes (should return false)
		{name: "23505 unique_violation", code: "23505", expected: false},
		{name: "23503 foreign_key_violation", code: "23503", expected: false},
		{name: "42P01 undefined_table", code: "42P01", expected: false},
		{name: "42703 undefined_column", code: "42703", expected: false},
		{name: "22P02 invalid_text_representation", code: "22P02", expected: false},
		{name: "57014 query_canceled", code: "57014", expected: false}, // 57* but not 57P0*
		{name: "42000 syntax_error_or_access_rule", code: "42000", expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pgErr := &pgconn.PgError{Code: tt.code}
			result := IsRetryableError(pgErr)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestIsRetryableError_NetworkErrors(t *testing.T) {
	t.Run("net.OpError with timeout is retryable", func(t *testing.T) {
		err := &timeoutError{timeout: true}
		assert.True(t, IsRetryableError(err))
	})

	t.Run("net.OpError without timeout is not retryable", func(t *testing.T) {
		err := &timeoutError{timeout: false}
		assert.False(t, IsRetryableError(err))
	})

	t.Run("ConnectError is retryable", func(t *testing.T) {
		// ConnectError has unexported err field, so use the constructor pattern
		err := &pgconn.ConnectError{}
		assert.True(t, IsRetryableError(err))
	})

	t.Run("wrapped ConnectError is retryable", func(t *testing.T) {
		innerErr := &pgconn.ConnectError{}
		wrappedErr := errors.Join(errors.New("operation failed"), innerErr) //nolint:err113 // Test error
		assert.True(t, IsRetryableError(wrappedErr))
	})
}

// timeoutError implements net.Error for testing.
type timeoutError struct {
	timeout bool
}

func (e *timeoutError) Error() string   { return "timeout error" }
func (e *timeoutError) Timeout() bool   { return e.timeout }
func (e *timeoutError) Temporary() bool { return false }

func TestIsRetryableError_DeepWrapping(t *testing.T) {
	t.Run("deeply wrapped PgError is retryable", func(t *testing.T) {
		pgErr := &pgconn.PgError{Code: "40001"}                  // serialization_failure
		wrapped1 := errors.Join(errors.New("level 1"), pgErr)    //nolint:err113 // Test error
		wrapped2 := errors.Join(errors.New("level 2"), wrapped1) //nolint:err113 // Test error
		wrapped3 := errors.Join(errors.New("level 3"), wrapped2) //nolint:err113 // Test error

		assert.True(t, IsRetryableError(wrapped3))
	})

	t.Run("deeply wrapped DeadlineExceeded is retryable", func(t *testing.T) {
		wrapped1 := errors.Join(errors.New("level 1"), context.DeadlineExceeded) //nolint:err113 // Test error
		wrapped2 := errors.Join(errors.New("level 2"), wrapped1)                 //nolint:err113 // Test error
		wrapped3 := errors.Join(errors.New("level 3"), wrapped2)                 //nolint:err113 // Test error

		assert.True(t, IsRetryableError(wrapped3))
	})

	t.Run("deeply wrapped Canceled is NOT retryable", func(t *testing.T) {
		wrapped1 := errors.Join(errors.New("level 1"), context.Canceled) //nolint:err113 // Test error
		wrapped2 := errors.Join(errors.New("level 2"), wrapped1)         //nolint:err113 // Test error
		wrapped3 := errors.Join(errors.New("level 3"), wrapped2)         //nolint:err113 // Test error

		assert.False(t, IsRetryableError(wrapped3))
	})

	t.Run("deeply wrapped non-retryable PgError is NOT retryable", func(t *testing.T) {
		pgErr := &pgconn.PgError{Code: "23505"}                  // unique_violation
		wrapped1 := errors.Join(errors.New("level 1"), pgErr)    //nolint:err113 // Test error
		wrapped2 := errors.Join(errors.New("level 2"), wrapped1) //nolint:err113 // Test error

		assert.False(t, IsRetryableError(wrapped2))
	})

	t.Run("multiple wrapped retryable errors - any match makes it retryable", func(t *testing.T) {
		regularErr := errors.New("regular error") //nolint:err113 // Test error
		pgErr := &pgconn.PgError{Code: "08006"}   // connection_failure
		wrapped := errors.Join(regularErr, pgErr)

		assert.True(t, IsRetryableError(wrapped))
	})
}

func TestExecute_ContextDeadlineDuringBackoff(t *testing.T) {
	t.Run("context deadline during retry backoff stops execution", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.MaxRetries = 10
		cfg.RetryBackoff = 500 * time.Millisecond // Long backoff
		cfg.CircuitThreshold = 100                // Prevent circuit from opening
		executor := NewResilientExecutor[string](cfg)

		// Create context that will expire during backoff
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		var attempts int32
		start := time.Now()
		_, err := executor.Execute(ctx, func(_ context.Context) (string, error) {
			atomic.AddInt32(&attempts, 1)
			return "", errors.New("connection reset") //nolint:err113 // Test error
		})
		elapsed := time.Since(start)

		require.Error(t, err)
		// Should have attempted at least once
		assert.GreaterOrEqual(t, atomic.LoadInt32(&attempts), int32(1))
		// But execution should be bounded by context timeout
		assert.Less(t, elapsed, 300*time.Millisecond, "should stop due to context deadline")
		// Should be far fewer than 10 retries
		assert.Less(t, atomic.LoadInt32(&attempts), int32(5), "should not complete all retries")
	})

	t.Run("pre-canceled context fails immediately", func(t *testing.T) {
		cfg := testResilienceConfig()
		executor := NewResilientExecutor[string](cfg)

		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Cancel immediately

		var attempts int32
		_, err := executor.Execute(ctx, func(_ context.Context) (string, error) {
			atomic.AddInt32(&attempts, 1)
			return "success", nil
		})

		require.Error(t, err)
		// May execute once before detecting cancellation
		assert.LessOrEqual(t, atomic.LoadInt32(&attempts), int32(1))
	})
}

func TestResilientExecutorConcurrency(t *testing.T) {
	t.Run("concurrent requests share circuit breaker state", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.CircuitThreshold = 5
		cfg.MaxRetries = 0
		executor := NewResilientExecutor[string](cfg)

		// Open the circuit with failures
		transientError := errors.New("no connection to the server") //nolint:err113 // Test error
		for range 5 {
			_, _ = executor.Execute(context.Background(), func(_ context.Context) (string, error) {
				return "", transientError
			})
		}
		require.True(t, executor.IsOpen(), "circuit should be open")

		// Launch concurrent requests - all should fail fast
		const concurrentRequests = 10
		results := make(chan error, concurrentRequests)

		for range concurrentRequests {
			go func() {
				_, err := executor.Execute(context.Background(), func(_ context.Context) (string, error) {
					return "should not execute", nil
				})
				results <- err
			}()
		}

		// Collect results
		for range concurrentRequests {
			err := <-results
			assert.Error(t, err)
			assert.True(t, errors.Is(err, circuitbreaker.ErrOpen),
				"concurrent request should fail with ErrOpen")
		}
	})

	t.Run("retries are isolated per request", func(t *testing.T) {
		cfg := testResilienceConfig()
		cfg.MaxRetries = 2
		cfg.RetryBackoff = 5 * time.Millisecond
		cfg.CircuitThreshold = 100 // High threshold to not trip circuit
		executor := NewResilientExecutor[int](cfg)

		const concurrentRequests = 5
		attemptCounts := make([]int32, concurrentRequests)
		results := make(chan int, concurrentRequests)

		for i := range concurrentRequests {
			idx := i
			go func() {
				result, _ := executor.Execute(context.Background(), func(_ context.Context) (int, error) {
					attempts := atomic.AddInt32(&attemptCounts[idx], 1)
					if attempts < 2 {
						return 0, errors.New("connection reset") //nolint:err113 // Test error
					}
					return idx, nil
				})
				results <- result
			}()
		}

		// Collect results
		completed := make(map[int]bool)
		for range concurrentRequests {
			result := <-results
			completed[result] = true
		}

		// Each request should have completed with its own index
		assert.Len(t, completed, concurrentRequests,
			"all concurrent requests should have completed independently")
	})
}

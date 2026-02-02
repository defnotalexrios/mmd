package pg

import (
	"context"
	"errors"
	"testing"
	"time"
)

// BenchmarkResilientExecutor measures the overhead of the resilience layer.
// The executor wraps every database operation, so overhead must be minimal.
//
// Run with: go test -bench=BenchmarkResilientExecutor -benchmem ./internal/gateways/pg/...
func BenchmarkResilientExecutor(b *testing.B) {
	cfg := ResilienceConfig{
		QueryTimeout:     5 * time.Second,
		MaxRetries:       3,
		RetryBackoff:     100 * time.Millisecond,
		CircuitThreshold: 5,
		CircuitTimeout:   30 * time.Second,
	}

	b.Run("successful_execution", func(b *testing.B) {
		executor := NewResilientExecutor[string](cfg)
		ctx := context.Background()

		b.ResetTimer()
		for range b.N {
			_, _ = executor.Execute(ctx, func(_ context.Context) (string, error) {
				return "success", nil
			})
		}
	})

	b.Run("circuit_state_check", func(b *testing.B) {
		executor := NewResilientExecutor[string](cfg)

		b.ResetTimer()
		for range b.N {
			_ = executor.IsClosed()
			_ = executor.IsOpen()
		}
	})
}

// BenchmarkIsRetryableError measures error classification performance.
// Called on every error to decide whether to retry.
func BenchmarkIsRetryableError(b *testing.B) {
	retryableErr := errors.New("connection reset by peer") //nolint:err113 // Benchmark error
	nonRetryableErr := errors.New("invalid input")         //nolint:err113 // Benchmark error
	deadlineErr := context.DeadlineExceeded

	b.Run("retryable_string_match", func(b *testing.B) {
		for range b.N {
			_ = IsRetryableError(retryableErr)
		}
	})

	b.Run("non_retryable", func(b *testing.B) {
		for range b.N {
			_ = IsRetryableError(nonRetryableErr)
		}
	})

	b.Run("context_deadline", func(b *testing.B) {
		for range b.N {
			_ = IsRetryableError(deadlineErr)
		}
	})

	b.Run("nil_error", func(b *testing.B) {
		for range b.N {
			_ = IsRetryableError(nil)
		}
	})
}

// BenchmarkConcurrentExecution measures performance under concurrent load.
func BenchmarkConcurrentExecution(b *testing.B) {
	cfg := ResilienceConfig{
		QueryTimeout:     5 * time.Second,
		MaxRetries:       3,
		RetryBackoff:     100 * time.Millisecond,
		CircuitThreshold: 100, // High threshold to avoid circuit opening
		CircuitTimeout:   30 * time.Second,
	}
	executor := NewResilientExecutor[string](cfg)
	ctx := context.Background()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = executor.Execute(ctx, func(_ context.Context) (string, error) {
				return "success", nil
			})
		}
	})
}

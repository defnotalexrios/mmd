package importer

import (
	"context"
	"log/slog"
	"time"

	"github.com/failsafe-go/failsafe-go"
	"github.com/failsafe-go/failsafe-go/retrypolicy"

	"github.com/alexrios/memed/internal/app/importer/config"
	"github.com/alexrios/memed/internal/gateways/pg"
)

// retryExecutor wraps operations with retry policy.
//
// Unlike the API server's ResilientExecutor, which includes a circuit breaker,
// the importer uses retry-only because it's single-threaded and batch-oriented.
// See config.ResilienceConfig godoc for detailed rationale.
type retryExecutor[T any] struct {
	executor failsafe.Executor[T]
	metrics  *ImportMetrics
}

// newRetryExecutor creates a retry-only executor for batch operations.
func newRetryExecutor[T any](cfg config.ResilienceConfig, metrics *ImportMetrics) *retryExecutor[T] {
	builder := retrypolicy.NewBuilder[T]().
		HandleIf(func(_ T, err error) bool {
			return pg.IsRetryableError(err)
		}).
		WithBackoff(cfg.RetryBackoff, 10*time.Second).
		WithMaxRetries(cfg.MaxRetries).
		WithJitterFactor(0.2).
		OnRetry(func(e failsafe.ExecutionEvent[T]) {
			slog.Warn("retrying batch operation",
				"attempt", e.Attempts(),
				"error", e.LastError())
			if metrics != nil {
				metrics.RecordRetry(e.Context())
			}
		})

	return &retryExecutor[T]{
		executor: failsafe.With[T](builder.Build()),
		metrics:  metrics,
	}
}

// execute runs the given function with retry protection.
func (r *retryExecutor[T]) execute(ctx context.Context, fn func(context.Context) (T, error)) (T, error) {
	return r.executor.WithContext(ctx).GetWithExecution(func(exec failsafe.Execution[T]) (T, error) {
		return fn(exec.Context())
	})
}

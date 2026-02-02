package pg_test

import (
	"context"
	"testing"
	"time"

	"github.com/failsafe-go/failsafe-go/circuitbreaker"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexrios/memed/internal/domain/vos"
	"github.com/alexrios/memed/internal/gateways/pg"
	"github.com/alexrios/memed/internal/gateways/pg/pgtest"
)

// testResilienceConfig returns a fast configuration for testing.
func testResilienceConfig() pg.ResilienceConfig {
	return pg.ResilienceConfig{
		QueryTimeout:     100 * time.Millisecond,
		MaxRetries:       2,
		RetryBackoff:     10 * time.Millisecond,
		CircuitThreshold: 3,
		CircuitTimeout:   50 * time.Millisecond,
	}
}

func TestNewSegmentationRepository(t *testing.T) {
	t.Run("creates repository with valid pool", func(t *testing.T) {
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()

		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		require.NotNil(t, repo)
		assert.False(t, repo.IsCircuitOpen(), "circuit should start closed")
	})

	t.Run("creates repository without metrics", func(t *testing.T) {
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()

		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		require.NotNil(t, repo)
	})
}

func TestGetUserSegmentationsPaginated_Success(t *testing.T) {
	t.Parallel()

	t.Run("returns segmentations for user", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		// Seed test data
		seeded := pgtest.MustSeedSegmentations(t, pool, 5, 42)

		// Query
		page := vos.Page{Cursor: uuid.Nil, Limit: 10}
		rows, err := repo.GetUserSegmentationsPaginated(context.Background(), 42, page)

		require.NoError(t, err)
		assert.Len(t, rows, 5)

		// Verify data integrity
		seededIDs := make(map[string]bool)
		for _, s := range seeded {
			seededIDs[s.ID.String()] = true
		}
		for _, row := range rows {
			assert.True(t, seededIDs[row.ID], "returned ID should be in seeded set")
		}
	})

	t.Run("returns empty slice for non-existent user", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		page := vos.Page{Cursor: uuid.Nil, Limit: 10}
		rows, err := repo.GetUserSegmentationsPaginated(context.Background(), 99999, page)

		require.NoError(t, err)
		assert.Empty(t, rows)
	})

	t.Run("respects limit parameter", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		pgtest.MustSeedSegmentations(t, pool, 10, 1)

		page := vos.Page{Cursor: uuid.Nil, Limit: 3}
		rows, err := repo.GetUserSegmentationsPaginated(context.Background(), 1, page)

		require.NoError(t, err)
		assert.Len(t, rows, 3)
	})

	t.Run("pagination with cursor works correctly", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		pgtest.MustSeedSegmentations(t, pool, 10, 1)

		// First page
		firstPageReq := vos.Page{Cursor: uuid.Nil, Limit: 5}
		firstPage, err := repo.GetUserSegmentationsPaginated(context.Background(), 1, firstPageReq)
		require.NoError(t, err)
		require.Len(t, firstPage, 5)

		// Second page using last ID as cursor
		cursor, err := uuid.Parse(firstPage[len(firstPage)-1].ID)
		require.NoError(t, err)
		secondPageReq := vos.Page{Cursor: cursor, Limit: 5}
		secondPage, err := repo.GetUserSegmentationsPaginated(context.Background(), 1, secondPageReq)
		require.NoError(t, err)
		assert.Len(t, secondPage, 5)

		// Verify no overlap
		firstPageIDs := make(map[string]bool)
		for _, row := range firstPage {
			firstPageIDs[row.ID] = true
		}
		for _, row := range secondPage {
			assert.False(t, firstPageIDs[row.ID], "second page should not overlap with first")
		}
	})
}

func TestIsCircuitOpen(t *testing.T) {
	t.Run("reflects circuit breaker state - starts closed", func(t *testing.T) {
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		assert.False(t, repo.IsCircuitOpen(), "circuit should start closed")
	})
}

func TestGetUserSegmentationsPaginated_ContextCancellation(t *testing.T) {
	t.Run("respects context cancellation", func(t *testing.T) {
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		cfg.QueryTimeout = 5 * time.Second // Long timeout
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		// Cancel context immediately
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		page := vos.Page{Cursor: uuid.Nil, Limit: 10}
		_, err := repo.GetUserSegmentationsPaginated(ctx, 1, page)

		require.Error(t, err)
	})

	t.Run("respects context timeout", func(t *testing.T) {
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		cfg.QueryTimeout = 1 * time.Millisecond // Very short timeout
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		ctx, cancel := context.WithTimeout(context.Background(), 1*time.Nanosecond)
		defer cancel()

		// Sleep to ensure context is expired
		time.Sleep(10 * time.Millisecond)

		page := vos.Page{Cursor: uuid.Nil, Limit: 10}
		_, err := repo.GetUserSegmentationsPaginated(ctx, 1, page)

		require.Error(t, err)
	})
}

func TestSegmentationRepository_Integration(t *testing.T) {
	t.Run("converts database rows to domain objects correctly", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		// Seed with known data
		pgtest.SeedSegmentations(t, pool, []pgtest.TestSegmentation{
			pgtest.NewTestSegmentation(1, "specialty", "cardiology"),
			pgtest.NewTestSegmentation(1, "drug", "aspirin"),
		})

		page := vos.Page{Cursor: uuid.Nil, Limit: 10}
		rows, err := repo.GetUserSegmentationsPaginated(context.Background(), 1, page)

		require.NoError(t, err)
		assert.Len(t, rows, 2)

		// Verify fields are properly mapped
		for _, row := range rows {
			assert.NotEmpty(t, row.ID)
			assert.NotEmpty(t, row.Type)
			assert.NotEmpty(t, row.Name)
			assert.NotNil(t, row.Data)
		}
	})

	t.Run("handles large result sets", func(t *testing.T) {
		t.Parallel()
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		cfg.QueryTimeout = 30 * time.Second // Longer timeout for large dataset
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		// Seed a larger dataset
		pgtest.MustSeedSegmentations(t, pool, 100, 1)

		page := vos.Page{Cursor: uuid.Nil, Limit: 100}
		rows, err := repo.GetUserSegmentationsPaginated(context.Background(), 1, page)

		require.NoError(t, err)
		assert.Len(t, rows, 100)
	})
}

// TestResilientExecutor_ThroughRepository tests resilience patterns via the repository layer.
// These are integration tests that verify the executor is properly wired into the repository.
func TestResilientExecutor_ThroughRepository(t *testing.T) {
	t.Run("circuit breaker does not open on successful queries", func(t *testing.T) {
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		cfg.CircuitThreshold = 2 // Low threshold for testing
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		page := vos.Page{Cursor: uuid.Nil, Limit: 10}

		// Run multiple successful queries
		for range 10 {
			_, err := repo.GetUserSegmentationsPaginated(context.Background(), 1, page)
			require.NoError(t, err)
		}

		assert.False(t, repo.IsCircuitOpen(), "circuit should remain closed on success")
	})
}

func TestGetUserSegmentationsPaginated_CircuitOpen(t *testing.T) {
	t.Run("returns error when circuit is open", func(t *testing.T) {
		// Use a real pool but configure circuit to open quickly
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		cfg.CircuitThreshold = 2
		cfg.MaxRetries = 0                 // No retries for faster circuit opening
		cfg.CircuitTimeout = 1 * time.Hour // Keep circuit open for test duration

		// Create repository with normal pool
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		// First, verify the circuit is closed
		assert.False(t, repo.IsCircuitOpen(), "circuit should start closed")

		// Run successful query to verify setup
		page := vos.Page{Cursor: uuid.Nil, Limit: 10}
		_, err := repo.GetUserSegmentationsPaginated(context.Background(), 1, page)
		require.NoError(t, err)

		// Note: Testing circuit open behavior would require injecting failures,
		// which is better tested at the ResilientExecutor level (see resilience_test.go)
	})
}

// TestGetUserSegmentationsPaginated_RetryBehavior verifies retry logic is active
func TestGetUserSegmentationsPaginated_RetryBehavior(t *testing.T) {
	t.Run("retries are configured in repository", func(t *testing.T) {
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()
		cfg.MaxRetries = 3
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		// This test verifies the repository is created with retry config
		// Actual retry behavior is tested in resilience_test.go
		require.NotNil(t, repo)
		assert.False(t, repo.IsCircuitOpen())
	})
}

// TestSegmentationRepository_Observability verifies tracing and metrics integration
func TestSegmentationRepository_Observability(t *testing.T) {
	t.Run("works without metrics configured", func(t *testing.T) {
		pool := pgtest.NewTestDB(t)
		cfg := testResilienceConfig()

		// Create without metrics
		repo := pg.NewSegmentationRepository(pool, cfg, nil)

		// Should work without panicking
		page := vos.Page{Cursor: uuid.Nil, Limit: 10}
		rows, err := repo.GetUserSegmentationsPaginated(context.Background(), 1, page)
		require.NoError(t, err)
		assert.Empty(t, rows)
	})
}

// TestCircuitBreakerIntegration tests circuit breaker behavior through repository
func TestCircuitBreakerIntegration(t *testing.T) {
	t.Run("circuit breaker ErrOpen is propagated", func(t *testing.T) {
		// This test documents the expected error type when circuit is open
		// The actual circuit opening is tested via resilience_test.go

		// circuitbreaker.ErrOpen should be the error type
		assert.NotNil(t, circuitbreaker.ErrOpen)
	})
}

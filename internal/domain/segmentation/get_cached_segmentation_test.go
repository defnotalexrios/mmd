package segmentation_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexrios/memed/internal/domain/entities"
	"github.com/alexrios/memed/internal/domain/segmentation"
	"github.com/alexrios/memed/internal/domain/vos"
	"github.com/alexrios/memed/internal/gateways/cache"
)

// mockFeatureFlagChecker is a test double for feature flag checking.
type mockFeatureFlagChecker struct {
	enabled bool
	flags   map[string]bool
}

func (m *mockFeatureFlagChecker) IsEnabled() bool {
	return m.enabled
}

func (m *mockFeatureFlagChecker) IsEnabledForUser(ctx context.Context, flagKey string, userID int32) bool {
	if !m.enabled {
		return false
	}
	enabled, ok := m.flags[flagKey]
	return ok && enabled
}

func (m *mockFeatureFlagChecker) IsFlagEnabled(ctx context.Context, flagKey string) bool {
	if !m.enabled {
		return false
	}
	enabled, ok := m.flags[flagKey]
	return ok && enabled
}

// mockRepository is a test double for segmentation repository.
type mockRepository struct {
	calls int
	data  []entities.Segmentation
}

func (m *mockRepository) GetUserSegmentationsPaginated(ctx context.Context, userID int32, page vos.Page) ([]entities.Segmentation, error) {
	m.calls++
	return m.data, nil
}

// mockKeyGenerator is a test double for cache key generation.
// Uses the same pattern as cache.KeyGenerator to ensure InvalidateUser works correctly.
type mockKeyGenerator struct{}

func (m *mockKeyGenerator) UserSegmentationsCacheKey(userID int32, cursor string) string {
	if cursor == "" {
		return fmt.Sprintf("segmentations:user:%d:first", userID)
	}
	return fmt.Sprintf("segmentations:user:%d:cursor:%s", userID, cursor)
}

func TestCachedUsecase_WithCacheDisabled(t *testing.T) {
	ctx := context.Background()

	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: uuid.New().String(), Type: entities.SegTypeSpecialty, Name: "Cardio", Data: []byte(`{}`)},
		},
	}

	// Use nil cache (cache disabled)
	// Feature flags disabled
	flipt := &mockFeatureFlagChecker{enabled: false}

	usecase := segmentation.NewCachedUsecase(repo, nil, flipt, &mockKeyGenerator{}, 5*time.Minute, nil)

	t.Run("always queries database", func(t *testing.T) {
		repo.calls = 0

		page, _ := vos.NewPage("", 10)

		// First request
		_, err := usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
			UserID: 1,
			Page:   page,
		})
		require.NoError(t, err)
		assert.Equal(t, 1, repo.calls)

		// Second request - should still query DB (no caching)
		_, err = usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
			UserID: 1,
			Page:   page,
		})
		require.NoError(t, err)
		assert.Equal(t, 2, repo.calls)
	})
}

func TestCachedUsecase_WithCacheEnabled(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx := context.Background()

	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: uuid.New().String(), Type: entities.SegTypeSpecialty, Name: "Cardio", Data: []byte(`{}`)},
			{ID: uuid.New().String(), Type: entities.SegTypeDrug, Name: "Aspirin", Data: []byte(`{}`)},
		},
	}

	// Try to use Redis cache
	redisCache, err := cache.NewRedis(cache.RedisConfig{
		Addr:    "localhost:6379",
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Skipf("Redis not available: %v", err)
	}
	defer func() { _ = redisCache.Close() }()

	// Clean up after test
	defer func() { _ = redisCache.InvalidateUser(ctx, 42) }()

	// Feature flags enabled with cache flag on
	flipt := &mockFeatureFlagChecker{
		enabled: true,
		flags:   map[string]bool{"enable-redis-cache": true},
	}

	usecase := segmentation.NewCachedUsecase(repo, redisCache, flipt, &mockKeyGenerator{}, 5*time.Minute, nil)

	t.Run("cache miss then cache hit", func(t *testing.T) {
		repo.calls = 0

		page, _ := vos.NewPage("", 10)

		// First request - cache miss
		output1, err := usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
			UserID: 42,
			Page:   page,
		})
		require.NoError(t, err)
		assert.Equal(t, 1, repo.calls, "First request should hit DB")
		assert.Len(t, output1.Specialties, 1)

		// Wait a bit for async cache write
		time.Sleep(100 * time.Millisecond)

		// Second request - should be cache hit
		output2, err := usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
			UserID: 42,
			Page:   page,
		})
		require.NoError(t, err)
		assert.Equal(t, 1, repo.calls, "Second request should use cache")
		assert.Len(t, output2.Specialties, 1)
	})

	t.Run("different user has separate cache", func(t *testing.T) {
		repo.calls = 0

		// Clean up before test
		_ = redisCache.InvalidateUser(ctx, 100)
		_ = redisCache.InvalidateUser(ctx, 101)
		time.Sleep(50 * time.Millisecond)

		page, _ := vos.NewPage("", 10)

		// Request for user 100
		_, err := usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
			UserID: 100,
			Page:   page,
		})
		require.NoError(t, err)

		// Wait for cache write
		time.Sleep(100 * time.Millisecond)

		callsAfterUser100 := repo.calls
		assert.GreaterOrEqual(t, callsAfterUser100, 1, "First user should hit DB")

		// Request for user 101 - different cache key
		_, err = usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
			UserID: 101,
			Page:   page,
		})
		require.NoError(t, err)

		// Wait for cache write
		time.Sleep(100 * time.Millisecond)

		callsAfterUser101 := repo.calls
		assert.Greater(t, callsAfterUser101, callsAfterUser100, "Different user should hit DB separately")
	})
}

func TestCachedUsecase_FeatureFlagDisabled(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx := context.Background()

	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: uuid.New().String(), Type: entities.SegTypeSpecialty, Name: "Cardio", Data: []byte(`{}`)},
		},
	}

	redisCache, err := cache.NewRedis(cache.RedisConfig{
		Addr:    "localhost:6379",
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Skipf("Redis not available: %v", err)
	}
	defer func() { _ = redisCache.Close() }()
	defer func() { _ = redisCache.InvalidateUser(ctx, 99) }()

	// Feature flags enabled but cache flag is OFF
	flipt := &mockFeatureFlagChecker{
		enabled: true,
		flags:   map[string]bool{"enable-redis-cache": false},
	}

	usecase := segmentation.NewCachedUsecase(repo, redisCache, flipt, &mockKeyGenerator{}, 5*time.Minute, nil)

	t.Run("flag disabled - no caching", func(t *testing.T) {
		repo.calls = 0

		page, _ := vos.NewPage("", 10)

		// Multiple requests
		for range 3 {
			_, err := usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
				UserID: 99,
				Page:   page,
			})
			require.NoError(t, err)
		}

		// All should hit DB
		assert.Equal(t, 3, repo.calls)
	})
}

func TestCachedUsecase_CacheFallback(t *testing.T) {
	ctx := context.Background()

	repo := &mockRepository{
		data: []entities.Segmentation{
			{ID: uuid.New().String(), Type: entities.SegTypeSpecialty, Name: "Cardio", Data: []byte(`{}`)},
		},
	}

	// Use nil cache (simulates Redis unavailable)
	// Flipt enabled but cache unavailable
	flipt := &mockFeatureFlagChecker{
		enabled: true,
		flags:   map[string]bool{"enable-redis-cache": true},
	}

	usecase := segmentation.NewCachedUsecase(repo, nil, flipt, &mockKeyGenerator{}, 5*time.Minute, nil)

	t.Run("graceful fallback when cache unavailable", func(t *testing.T) {
		repo.calls = 0

		page, _ := vos.NewPage("", 10)

		// Should still work, just without caching
		output, err := usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
			UserID: 1,
			Page:   page,
		})
		require.NoError(t, err)
		assert.Len(t, output.Specialties, 1)
		assert.Equal(t, 1, repo.calls)
	})
}

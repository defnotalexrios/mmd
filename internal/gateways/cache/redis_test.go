package cache_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexrios/memed/internal/domain/segmentation"
	"github.com/alexrios/memed/internal/gateways/cache"
)

// Test error sentinels.
var (
	errCacheMiss    = errors.New("cache miss")
	errDataMismatch = errors.New("data mismatch")
)

// TestRedisCache_BasicOperations tests basic cache operations.
func TestRedisCache_BasicOperations(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx := context.Background()
	keyGen := cache.NewKeyGenerator()

	// Create cache
	redisCache, err := cache.NewRedis(cache.RedisConfig{
		Addr:    "localhost:6379",
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Skipf("Redis not available: %v", err)
	}
	defer func() { _ = redisCache.Close() }()

	// Clean up
	defer func() { _ = redisCache.InvalidateUser(ctx, 999) }()

	t.Run("set and get", func(t *testing.T) {
		data := &segmentation.CachedResult{
			UserID:     999,
			NextCursor: "test-cursor",
			Specialties: []segmentation.SegmentationView{
				{ID: "1", Name: "Cardiology", Data: []byte(`{"code":"CARD"}`)},
			},
		}

		// Set
		err := redisCache.Set(ctx, keyGen.UserSegmentationsCacheKey(999, ""), data, 5*time.Minute)
		require.NoError(t, err)

		// Get
		cached, err := redisCache.Get(ctx, keyGen.UserSegmentationsCacheKey(999, ""))
		require.NoError(t, err)
		require.NotNil(t, cached)

		assert.Equal(t, data.UserID, cached.UserID)
		assert.Equal(t, data.NextCursor, cached.NextCursor)
		assert.Len(t, cached.Specialties, 1)
		assert.Equal(t, "Cardiology", cached.Specialties[0].Name)
	})

	t.Run("cache miss returns nil", func(t *testing.T) {
		cached, err := redisCache.Get(ctx, keyGen.UserSegmentationsCacheKey(99999, "nonexistent"))
		require.NoError(t, err)
		assert.Nil(t, cached)
	})

	t.Run("ttl expiration", func(t *testing.T) {
		data := &segmentation.CachedResult{
			UserID: 888,
		}

		// Set with 1 second TTL
		err := redisCache.Set(ctx, keyGen.UserSegmentationsCacheKey(888, ""), data, 1*time.Second)
		require.NoError(t, err)

		// Should exist immediately
		cached, err := redisCache.Get(ctx, keyGen.UserSegmentationsCacheKey(888, ""))
		require.NoError(t, err)
		assert.NotNil(t, cached)

		// Wait for expiration
		time.Sleep(2 * time.Second)

		// Should be expired
		cached, err = redisCache.Get(ctx, keyGen.UserSegmentationsCacheKey(888, ""))
		require.NoError(t, err)
		assert.Nil(t, cached)
	})

	t.Run("invalidate user", func(t *testing.T) {
		// Create multiple entries for same user
		data := &segmentation.CachedResult{UserID: 777}

		err := redisCache.Set(ctx, keyGen.UserSegmentationsCacheKey(777, ""), data, 5*time.Minute)
		require.NoError(t, err)
		err = redisCache.Set(ctx, keyGen.UserSegmentationsCacheKey(777, "cursor1"), data, 5*time.Minute)
		require.NoError(t, err)

		// Invalidate all for user
		err = redisCache.InvalidateUser(ctx, 777)
		require.NoError(t, err)

		// Both should be gone
		cached, _ := redisCache.Get(ctx, keyGen.UserSegmentationsCacheKey(777, ""))
		assert.Nil(t, cached)
		cached, _ = redisCache.Get(ctx, keyGen.UserSegmentationsCacheKey(777, "cursor1"))
		assert.Nil(t, cached)
	})
}

// TestRedisCache_ConcurrentGetSet tests concurrent Get/Set operations.
func TestRedisCache_ConcurrentGetSet(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx := context.Background()
	keyGen := cache.NewKeyGenerator()

	redisCache, err := cache.NewRedis(cache.RedisConfig{
		Addr:    "localhost:6379",
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Skipf("Redis not available: %v", err)
	}
	defer func() { _ = redisCache.Close() }()

	const (
		numGoroutines = 50
		numOperations = 100
		testUserID    = int32(10001)
	)

	// Clean up before and after
	defer func() { _ = redisCache.InvalidateUser(ctx, testUserID) }()
	_ = redisCache.InvalidateUser(ctx, testUserID)

	var wg sync.WaitGroup
	errChan := make(chan error, numGoroutines*numOperations)

	// Launch concurrent Get/Set operations
	for i := range numGoroutines {
		wg.Add(1)
		go func(goroutineID int) {
			defer wg.Done()

			for j := range numOperations {
				cursor := fmt.Sprintf("cursor-%d-%d", goroutineID, j)
				key := keyGen.UserSegmentationsCacheKey(testUserID, cursor)

				data := &segmentation.CachedResult{
					UserID:     testUserID,
					NextCursor: cursor,
					Specialties: []segmentation.SegmentationView{
						{ID: fmt.Sprintf("id-%d", j), Name: "Test"},
					},
				}

				// Set
				if err := redisCache.Set(ctx, key, data, 5*time.Minute); err != nil {
					errChan <- fmt.Errorf("set failed: %w", err)
					return
				}

				// Get
				cached, err := redisCache.Get(ctx, key)
				if err != nil {
					errChan <- fmt.Errorf("get failed: %w", err)
					return
				}

				if cached == nil {
					errChan <- fmt.Errorf("%w: key %s", errCacheMiss, key)
					return
				}

				if cached.NextCursor != cursor {
					errChan <- fmt.Errorf("%w: expected cursor %s, got %s", errDataMismatch, cursor, cached.NextCursor)
					return
				}
			}
		}(i)
	}

	wg.Wait()
	close(errChan)

	// Check for errors
	var errors []error
	for err := range errChan {
		errors = append(errors, err)
	}
	require.Empty(t, errors, "concurrent operations produced errors: %v", errors)
}

// TestRedisCache_SetDoesNotMutateInput verifies that Set does not mutate the input struct.
func TestRedisCache_SetDoesNotMutateInput(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx := context.Background()
	keyGen := cache.NewKeyGenerator()

	redisCache, err := cache.NewRedis(cache.RedisConfig{
		Addr:    "localhost:6379",
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Skipf("Redis not available: %v", err)
	}
	defer func() { _ = redisCache.Close() }()

	const testUserID = int32(10002)
	defer func() { _ = redisCache.InvalidateUser(ctx, testUserID) }()

	// Create data with zero CachedAt
	data := &segmentation.CachedResult{
		UserID:     testUserID,
		NextCursor: "test",
	}

	// Verify CachedAt is zero before Set
	assert.True(t, data.CachedAt.IsZero(), "CachedAt should be zero before Set")

	// Set should not mutate input
	err = redisCache.Set(ctx, keyGen.UserSegmentationsCacheKey(testUserID, ""), data, 5*time.Minute)
	require.NoError(t, err)

	// Verify CachedAt is still zero (not mutated)
	assert.True(t, data.CachedAt.IsZero(), "CachedAt should remain zero after Set (no mutation)")

	// Verify the cached data has CachedAt set
	cached, err := redisCache.Get(ctx, keyGen.UserSegmentationsCacheKey(testUserID, ""))
	require.NoError(t, err)
	require.NotNil(t, cached)
	assert.False(t, cached.CachedAt.IsZero(), "cached data should have CachedAt set")
}

// TestRedisCache_ConcurrentInvalidateUser tests concurrent InvalidateUser operations.
func TestRedisCache_ConcurrentInvalidateUser(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx := context.Background()
	keyGen := cache.NewKeyGenerator()

	redisCache, err := cache.NewRedis(cache.RedisConfig{
		Addr:    "localhost:6379",
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Skipf("Redis not available: %v", err)
	}
	defer func() { _ = redisCache.Close() }()

	const (
		numGoroutines = 10
		numEntries    = 20
		testUserID    = int32(10003)
	)

	// Setup: create some cache entries
	for i := range numEntries {
		data := &segmentation.CachedResult{UserID: testUserID}
		key := keyGen.UserSegmentationsCacheKey(testUserID, fmt.Sprintf("cursor-%d", i))
		err := redisCache.Set(ctx, key, data, 5*time.Minute)
		require.NoError(t, err)
	}

	var wg sync.WaitGroup
	errChan := make(chan error, numGoroutines)

	// Launch concurrent InvalidateUser operations
	for range numGoroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := redisCache.InvalidateUser(ctx, testUserID); err != nil {
				errChan <- err
			}
		}()
	}

	wg.Wait()
	close(errChan)

	// Check for errors
	for err := range errChan {
		t.Errorf("InvalidateUser failed: %v", err)
	}

	// Verify all entries are invalidated
	for i := range numEntries {
		key := keyGen.UserSegmentationsCacheKey(testUserID, fmt.Sprintf("cursor-%d", i))
		cached, err := redisCache.Get(ctx, key)
		require.NoError(t, err)
		assert.Nil(t, cached, "expected cache miss after invalidation for key %s", key)
	}
}

// TestRedisCache_ContextCancellation tests behavior when context is cancelled.
func TestRedisCache_ContextCancellation(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	redisCache, err := cache.NewRedis(cache.RedisConfig{
		Addr:    "localhost:6379",
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Skipf("Redis not available: %v", err)
	}
	defer func() { _ = redisCache.Close() }()

	t.Run("cancelled context on Get", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Cancel immediately

		_, err := redisCache.Get(ctx, "any-key")
		assert.Error(t, err, "expected error with cancelled context")
	})

	t.Run("cancelled context on Set", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Cancel immediately

		data := &segmentation.CachedResult{UserID: 1}
		err := redisCache.Set(ctx, "any-key", data, time.Hour)
		assert.Error(t, err, "expected error with cancelled context")
	})

	t.Run("cancelled context on InvalidateUser", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Cancel immediately

		err := redisCache.InvalidateUser(ctx, 99999)
		assert.Error(t, err, "expected error with cancelled context")
	})
}

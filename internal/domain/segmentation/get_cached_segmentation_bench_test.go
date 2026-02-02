package segmentation_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/alexrios/memed/internal/domain/entities"
	"github.com/alexrios/memed/internal/domain/segmentation"
	"github.com/alexrios/memed/internal/domain/vos"
	"github.com/alexrios/memed/internal/gateways/cache"
)

// BenchmarkCachedUsecase_WithRedis benchmarks cache performance.
func BenchmarkCachedUsecase_WithRedis(b *testing.B) {
	ctx := context.Background()

	// Setup repository with data
	repo := &mockRepository{
		data: make([]entities.Segmentation, 100),
	}
	for i := range 100 {
		repo.data[i] = entities.Segmentation{
			ID:   uuid.New().String(),
			Type: entities.SegTypeSpecialty,
			Name: "Specialty",
			Data: []byte(`{"test":true}`),
		}
	}

	// Try Redis, fallback to Noop
	redisCache, err := cache.NewRedis(cache.RedisConfig{
		Addr:    "localhost:6379",
		Timeout: 2 * time.Second,
	})

	var testCache segmentation.Cache
	if err != nil {
		b.Logf("Redis not available, using nil cache: %v", err)
		testCache = nil
	} else {
		testCache = redisCache
		defer func() { _ = redisCache.Close() }()
		defer func() { _ = redisCache.InvalidateUser(ctx, 1) }()
	}

	// Feature flags enabled
	flipt := &mockFeatureFlagChecker{
		enabled: true,
		flags:   map[string]bool{"enable-redis-cache": true},
	}

	usecase := segmentation.NewCachedUsecase(repo, testCache, flipt, &mockKeyGenerator{}, 5*time.Minute, nil)

	page, _ := vos.NewPage("", 50)

	// Warm up cache
	_, _ = usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
		UserID: 1,
		Page:   page,
	})
	time.Sleep(100 * time.Millisecond) // Wait for async cache write

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
				UserID: 1,
				Page:   page,
			})
		}
	})
}

// BenchmarkCachedUsecase_NoCache benchmarks without cache.
func BenchmarkCachedUsecase_NoCache(b *testing.B) {
	ctx := context.Background()

	repo := &mockRepository{
		data: make([]entities.Segmentation, 100),
	}
	for i := range 100 {
		repo.data[i] = entities.Segmentation{
			ID:   uuid.New().String(),
			Type: entities.SegTypeSpecialty,
			Name: "Specialty",
			Data: []byte(`{"test":true}`),
		}
	}

	// Nil cache = no caching
	// Feature flags disabled
	flipt := &mockFeatureFlagChecker{enabled: false}

	usecase := segmentation.NewCachedUsecase(repo, nil, flipt, &mockKeyGenerator{}, 5*time.Minute, nil)

	page, _ := vos.NewPage("", 50)

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = usecase.GetUserSegmentations(ctx, segmentation.GetUserSegmentationsInput{
				UserID: 1,
				Page:   page,
			})
		}
	})
}

// Benchmark comparison:
// go test -bench=. -benchmem ./internal/domain/segmentation/...
//
// Expected results:
// - With Redis:    ~500-1000 ns/op (cache hit)
// - Without cache: ~5000-10000 ns/op (DB query)
// - Speedup:       ~10x

// Package segmentation provides the business logic for user segmentation queries.
package segmentation

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/alexrios/memed/internal/domain/entities"
)

// FeatureFlagChecker defines the interface for checking feature flags.
// The domain depends on this abstraction; infrastructure provides the implementation.
type FeatureFlagChecker interface {
	// IsEnabledForUser checks if a feature flag is enabled for a specific user.
	// Use this for user-specific rollouts and A/B testing.
	IsEnabledForUser(ctx context.Context, flagKey string, userID int32) bool

	// IsFlagEnabled checks if a feature flag is enabled globally.
	// Use this for system-wide feature toggles that don't depend on user context.
	IsFlagEnabled(ctx context.Context, flagKey string) bool

	// IsEnabled returns true if the feature flag system is enabled and initialized.
	IsEnabled() bool
}

// Feature flag keys used by the segmentation domain.
const (
	// FlagEnableRedisCache controls Redis caching for segmentation queries.
	// When enabled for a user, their queries are cached in Redis.
	FlagEnableRedisCache = "enable-redis-cache"
)

// Cache defines the interface for caching segmentation data.
// The domain defines this interface; gateways provide the implementation.
//
// IMPORTANT: This interface uses only domain types. Gateways are responsible
// for serializing/deserializing to their storage format internally.
type Cache interface {
	// Get retrieves segmentations from cache.
	// Returns nil if cache miss or cache is unavailable.
	Get(ctx context.Context, key string) (*CachedResult, error)

	// Set stores segmentations in cache with TTL.
	Set(ctx context.Context, key string, data *CachedResult, ttl time.Duration) error

	// InvalidateUser removes all cached entries for a user.
	InvalidateUser(ctx context.Context, userID int32) error

	// IsHealthy returns true if the cache is available.
	IsHealthy(ctx context.Context) bool
}

// CachedResult holds cached segmentation data using domain types only.
// This is NOT a serialization format - gateways handle serialization internally.
type CachedResult struct {
	UserID      int32
	Specialties []SegmentationView
	Drugs       []SegmentationView
	Patients    []SegmentationView
	NextCursor  string
	CachedAt    time.Time
}

// SegmentationView is a read-only view of segmentation data for caching.
// This is a value object with no behavior.
type SegmentationView struct {
	ID   string
	Name string
	Data []byte
}

// CacheKeyGenerator defines the interface for generating cache keys.
// This is typically implemented by the cache layer or a dedicated key generator.
type CacheKeyGenerator interface {
	UserSegmentationsCacheKey(userID int32, cursor string) string
}

// CachedUsecase extends the base GetUserSegmentationsUsecase with caching support.
// Feature flag checking is done per-request to support gradual rollouts.
type CachedUsecase struct {
	base     *GetUserSegmentationsUsecase
	cache    Cache
	flipt    FeatureFlagChecker
	cacheTTL time.Duration
	keyGen   CacheKeyGenerator
	metrics  *BusinessMetrics
}

// NewCachedUsecase creates a new cached usecase.
// If cache or flipt is nil, the usecase falls back to database-only operation.
// Metrics is optional; if nil, no cache metrics will be recorded.
func NewCachedUsecase(repo GetUserSegmentationsRelationalRepository, cache Cache, flipt FeatureFlagChecker, keyGen CacheKeyGenerator, cacheTTL time.Duration, metrics *BusinessMetrics) *CachedUsecase {
	return &CachedUsecase{
		base:     NewGetUserSegmentationsUsecase(repo),
		cache:    cache,
		flipt:    flipt,
		cacheTTL: cacheTTL,
		keyGen:   keyGen,
		metrics:  metrics,
	}
}

// GetUserSegmentations retrieves segmentations with cache-aside pattern.
// Cache is only used if the feature flag "enable-redis-cache" is enabled for the user.
func (u *CachedUsecase) GetUserSegmentations(ctx context.Context, input GetUserSegmentationsInput) (GetUserSegmentationsOutput, error) {
	ctx, span := tracer.Start(ctx, "CachedUsecase.GetUserSegmentations")
	defer span.End()

	span.SetAttributes(
		attribute.Int("user_id", int(input.UserID)),
		attribute.Int("limit", int(input.Page.Limit)),
	)

	// Check if caching should be used for this user
	if !u.shouldUseCache(ctx, input.UserID) {
		span.SetAttributes(attribute.Bool("cache_enabled", false))
		return u.base.GetUserSegmentations(ctx, input)
	}
	span.SetAttributes(attribute.Bool("cache_enabled", true))

	// Try to get from cache first
	cursorStr := ""
	if !input.Page.IsFirstPage() {
		cursorStr = input.Page.Cursor.String()
	}
	cacheKey := u.keyGen.UserSegmentationsCacheKey(input.UserID, cursorStr)
	cached, err := u.cache.Get(ctx, cacheKey)

	if err != nil {
		slog.Warn("cache get failed", "error", err, "user_id", input.UserID)
		// Fall through to database on cache error
	} else if cached != nil {
		span.SetAttributes(attribute.Bool("cache_hit", true))
		u.metrics.RecordCacheHit(ctx)
		slog.Debug("cache hit", "user_id", input.UserID, "cursor", cursorStr)
		return u.fromCached(cached), nil
	}

	// Cache miss - fetch from database
	span.SetAttributes(attribute.Bool("cache_hit", false))
	u.metrics.RecordCacheMiss(ctx)
	slog.Debug("cache miss", "user_id", input.UserID, "cursor", cursorStr)
	output, err := u.base.GetUserSegmentations(ctx, input)
	if err != nil {
		return output, err
	}

	// Store in cache synchronously to ensure consistency
	// Use request context with bounded timeout to preserve trace propagation
	// and respect request cancellation
	const maxCacheTimeout = 100 * time.Millisecond
	cacheTimeout := maxCacheTimeout

	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining < cacheTimeout {
			cacheTimeout = remaining
		}
		if remaining <= 0 {
			// Request already timed out, skip cache write
			slog.Debug("skipping cache set, request deadline exceeded", "user_id", input.UserID)
			return output, nil
		}
	}

	cacheCtx, cancel := context.WithTimeout(ctx, cacheTimeout)
	defer cancel()

	if err := u.cache.Set(cacheCtx, cacheKey, u.toCached(input.UserID, &output), u.cacheTTL); err != nil {
		slog.Warn("cache set failed", "error", err, "user_id", input.UserID)
		// Don't fail the request if cache set fails
	}

	return output, nil
}

// shouldUseCache checks if caching should be used for this user.
func (u *CachedUsecase) shouldUseCache(ctx context.Context, userID int32) bool {
	// No cache configured
	if u.cache == nil {
		return false
	}

	// Check if cache is healthy
	if !u.cache.IsHealthy(ctx) {
		slog.Debug("cache unhealthy, skipping")
		return false
	}

	// No feature flag checker or feature flags disabled
	// Enable cache for all (gradual rollout complete)
	if u.flipt == nil || !u.flipt.IsEnabled() {
		return true
	}

	// Check feature flag
	return u.flipt.IsEnabledForUser(ctx, FlagEnableRedisCache, userID)
}

// fromCached converts cached data to usecase output.
func (u *CachedUsecase) fromCached(cached *CachedResult) GetUserSegmentationsOutput {
	output := GetUserSegmentationsOutput{
		NextCursor: cached.NextCursor,
	}

	// Convert cached views to domain entities (type is reconstructed from category)
	for _, s := range cached.Specialties {
		output.Specialties = append(output.Specialties, entities.Segmentation{
			ID:   s.ID,
			Type: entities.SegTypeSpecialty,
			Name: s.Name,
			Data: s.Data,
		})
	}

	for _, d := range cached.Drugs {
		output.Drugs = append(output.Drugs, entities.Segmentation{
			ID:   d.ID,
			Type: entities.SegTypeDrug,
			Name: d.Name,
			Data: d.Data,
		})
	}

	for _, p := range cached.Patients {
		output.Patients = append(output.Patients, entities.Segmentation{
			ID:   p.ID,
			Type: entities.SegTypePatient,
			Name: p.Name,
			Data: p.Data,
		})
	}

	return output
}

// toCached converts usecase output to cached data.
func (u *CachedUsecase) toCached(userID int32, output *GetUserSegmentationsOutput) *CachedResult {
	cached := &CachedResult{
		UserID:     userID,
		NextCursor: output.NextCursor,
	}

	for _, s := range output.Specialties {
		cached.Specialties = append(cached.Specialties, SegmentationView{
			ID:   s.ID,
			Name: s.Name,
			Data: s.Data,
		})
	}

	for _, d := range output.Drugs {
		cached.Drugs = append(cached.Drugs, SegmentationView{
			ID:   d.ID,
			Name: d.Name,
			Data: d.Data,
		})
	}

	for _, p := range output.Patients {
		cached.Patients = append(cached.Patients, SegmentationView{
			ID:   p.ID,
			Name: p.Name,
			Data: p.Data,
		})
	}

	return cached
}

// InvalidateCache invalidates all cached data for a user.
// Call this when segmentations are updated (e.g., after import).
func (u *CachedUsecase) InvalidateCache(ctx context.Context, userID int32) error {
	if u.cache == nil {
		return nil
	}

	return u.cache.InvalidateUser(ctx, userID)
}

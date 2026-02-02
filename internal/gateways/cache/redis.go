package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/alexrios/memed/internal/domain/segmentation"
)

// RedisConfig holds Redis connection configuration.
type RedisConfig struct {
	Addr     string
	Password string
	DB       int
	Timeout  time.Duration
}

// RedisCache implements a Redis-based cache for segmentation data.
// It serializes domain types to JSON internally while exposing domain interfaces.
type RedisCache struct {
	client *redis.Client
	config RedisConfig
}

// NewRedis creates a new Redis cache instance.
func NewRedis(config RedisConfig) (*RedisCache, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     config.Addr,
		Password: config.Password,
		DB:       config.DB,
	})

	// Verify connection
	ctx, cancel := context.WithTimeout(context.Background(), config.Timeout)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("connecting to redis: %w", err)
	}

	slog.Info("redis cache connected", "addr", config.Addr)

	return &RedisCache{
		client: client,
		config: config,
	}, nil
}

// Close closes the Redis connection.
func (c *RedisCache) Close() error {
	return c.client.Close()
}

// cacheData is the internal serialization format for Redis.
// This is NOT exposed to the domain - it's an implementation detail.
type cacheData struct {
	UserID      int32               `json:"user_id"`
	Specialties []cacheSegmentation `json:"specialties"`
	Drugs       []cacheSegmentation `json:"drugs"`
	Patients    []cacheSegmentation `json:"patients"`
	NextCursor  string              `json:"next_cursor,omitempty"`
	CachedAt    time.Time           `json:"cached_at"`
}

// cacheSegmentation is the internal serialization format for a single segmentation.
type cacheSegmentation struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

// Get retrieves segmentations from cache.
// Returns nil if not found or expired.
func (c *RedisCache) Get(ctx context.Context, key string) (*segmentation.CachedResult, error) {
	data, err := c.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil // Cache miss
	}
	if err != nil {
		return nil, fmt.Errorf("redis get: %w", err)
	}

	var cached cacheData
	if err := json.Unmarshal(data, &cached); err != nil {
		return nil, fmt.Errorf("unmarshal cached data: %w", err)
	}

	slog.Debug("cache hit", "key", key, "cached_at", cached.CachedAt)

	// Convert internal format to a domain type
	return &segmentation.CachedResult{
		UserID:      cached.UserID,
		Specialties: toDomainViews(cached.Specialties),
		Drugs:       toDomainViews(cached.Drugs),
		Patients:    toDomainViews(cached.Patients),
		NextCursor:  cached.NextCursor,
		CachedAt:    cached.CachedAt,
	}, nil
}

// Set stores segmentations in cache with TTL.
func (c *RedisCache) Set(ctx context.Context, key string, data *segmentation.CachedResult, ttl time.Duration) error {
	// Convert domain type to internal serialization format
	cachePayload := cacheData{
		UserID:      data.UserID,
		Specialties: toCacheSegmentations(data.Specialties),
		Drugs:       toCacheSegmentations(data.Drugs),
		Patients:    toCacheSegmentations(data.Patients),
		NextCursor:  data.NextCursor,
		CachedAt:    time.Now(),
	}

	jsonData, err := json.Marshal(cachePayload)
	if err != nil {
		return fmt.Errorf("marshal cache data: %w", err)
	}

	if err := c.client.Set(ctx, key, jsonData, ttl).Err(); err != nil {
		return fmt.Errorf("redis set: %w", err)
	}

	slog.Debug("cache set", "key", key, "ttl", ttl)
	return nil
}

// toDomainViews converts an internal cache format to domain SegmentationView.
func toDomainViews(segs []cacheSegmentation) []segmentation.SegmentationView {
	result := make([]segmentation.SegmentationView, len(segs))
	for i, s := range segs {
		result[i] = segmentation.SegmentationView{
			ID:   s.ID,
			Name: s.Name,
			Data: s.Data,
		}
	}
	return result
}

// toCacheSegmentations converts domain SegmentationView to internal cache format.
func toCacheSegmentations(views []segmentation.SegmentationView) []cacheSegmentation {
	result := make([]cacheSegmentation, len(views))
	for i, v := range views {
		result[i] = cacheSegmentation{
			ID:   v.ID,
			Name: v.Name,
			Data: v.Data,
		}
	}
	return result
}

// Invalidate removes a key from cache.
func (c *RedisCache) Invalidate(ctx context.Context, key string) error {
	if err := c.client.Del(ctx, key).Err(); err != nil {
		return fmt.Errorf("redis del: %w", err)
	}

	slog.Debug("cache invalidated", "key", key)
	return nil
}

// InvalidateUser clears all cache entries for a user.
func (c *RedisCache) InvalidateUser(ctx context.Context, userID int32) error {
	pattern := fmt.Sprintf("segmentations:user:%d:*", userID)

	// Use scan with count hint to avoid O(N) keyspace iteration.
	// Count=100 limits keys returned per iteration (not total).
	const scanCount = 100
	iter := c.client.Scan(ctx, 0, pattern, scanCount).Iterator()
	keys := make([]string, 0, scanCount)

	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}

	if err := iter.Err(); err != nil {
		return fmt.Errorf("scan keys: %w", err)
	}

	if len(keys) > 0 {
		// Use Unlink for non-blocking deletion (keys removed asynchronously)
		// This is faster than Del for large keysets as it doesn't block Redis
		if err := c.client.Unlink(ctx, keys...).Err(); err != nil {
			return fmt.Errorf("delete keys: %w", err)
		}
	}

	slog.Info("cache invalidated for user", "user_id", userID, "keys_count", len(keys))
	return nil
}

// Stats returns cache statistics.
func (c *RedisCache) Stats(ctx context.Context) (map[string]interface{}, error) {
	info, err := c.client.Info(ctx, "stats").Result()
	if err != nil {
		return nil, fmt.Errorf("redis info: %w", err)
	}

	return map[string]interface{}{
		"info": info,
	}, nil
}

// IsHealthy checks if Redis connection is healthy.
func (c *RedisCache) IsHealthy(ctx context.Context) bool {
	err := c.client.Ping(ctx).Err()
	if err != nil {
		slog.Warn("redis health check failed", "error", err)
		return false
	}
	return true
}

// Package cache provides caching implementations for segmentation data.
package cache

import (
	"fmt"

	"github.com/alexrios/memed/internal/domain/segmentation"
)

// KeyGenerator implements the domain's CacheKeyGenerator interface.
type KeyGenerator struct{}

// NewKeyGenerator creates a new cache key generator.
func NewKeyGenerator() *KeyGenerator {
	return &KeyGenerator{}
}

// UserSegmentationsCacheKey generates a cache key for user segmentations.
func (k *KeyGenerator) UserSegmentationsCacheKey(userID int32, cursor string) string {
	if cursor == "" {
		return fmt.Sprintf("segmentations:user:%d:first", userID)
	}
	return fmt.Sprintf("segmentations:user:%d:cursor:%s", userID, cursor)
}

// Ensure KeyGenerator implements the domain interface.
var _ segmentation.CacheKeyGenerator = (*KeyGenerator)(nil)

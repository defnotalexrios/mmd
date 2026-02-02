package segmentation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewBusinessMetrics(t *testing.T) {
	metrics, err := NewBusinessMetrics()
	require.NoError(t, err)
	assert.NotNil(t, metrics)
	assert.NotNil(t, metrics.segmentationsReturned)
	assert.NotNil(t, metrics.queriesByType)
}

func TestBusinessMetrics_RecordSegmentations(t *testing.T) {
	ctx := context.Background()

	metrics, err := NewBusinessMetrics()
	require.NoError(t, err)

	// Should not panic when recording
	assert.NotPanics(t, func() {
		metrics.RecordSegmentations(ctx, 123, 5, 3, 2)
	})

	// Should handle zero values
	assert.NotPanics(t, func() {
		metrics.RecordSegmentations(ctx, 456, 0, 0, 0)
	})

	// Should handle partial data
	assert.NotPanics(t, func() {
		metrics.RecordSegmentations(ctx, 789, 10, 0, 5)
	})
}

func TestBusinessMetrics_RecordEmptyQuery(t *testing.T) {
	ctx := context.Background()

	metrics, err := NewBusinessMetrics()
	require.NoError(t, err)

	// Should not panic when recording empty query
	assert.NotPanics(t, func() {
		metrics.RecordEmptyQuery(ctx, 999)
	})
}

func TestBusinessMetrics_NilSafety(t *testing.T) {
	ctx := context.Background()

	var nilMetrics *BusinessMetrics

	// All methods should be safe to call on nil
	assert.NotPanics(t, func() {
		nilMetrics.RecordSegmentations(ctx, 123, 5, 3, 2)
		nilMetrics.RecordEmptyQuery(ctx, 999)
	})
}

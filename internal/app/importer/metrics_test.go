package importer

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewImportMetrics(t *testing.T) {
	metrics, err := NewImportMetrics()
	require.NoError(t, err)
	assert.NotNil(t, metrics)
}

func TestImportMetrics_RecordBatch(t *testing.T) {
	ctx := context.Background()

	metrics, err := NewImportMetrics()
	require.NoError(t, err)

	// Should not panic when recording
	assert.NotPanics(t, func() {
		metrics.RecordBatch(ctx, 1000, true)
		metrics.RecordBatch(ctx, 500, false)
	})
}

func TestImportMetrics_RecordError(t *testing.T) {
	ctx := context.Background()

	metrics, err := NewImportMetrics()
	require.NoError(t, err)

	// Should not panic when recording errors
	assert.NotPanics(t, func() {
		metrics.RecordError(ctx, "parse")
		metrics.RecordError(ctx, "csv_read")
		metrics.RecordError(ctx, "validation")
	})
}

func TestImportMetrics_RecordImportComplete(t *testing.T) {
	ctx := context.Background()

	metrics, err := NewImportMetrics()
	require.NoError(t, err)

	// Should not panic when recording completion
	// Row counts are tracked separately by counters, not as histogram attributes
	assert.NotPanics(t, func() {
		metrics.RecordImportComplete(ctx, 30.5, true)
		metrics.RecordImportComplete(ctx, 5.0, false)
	})
}

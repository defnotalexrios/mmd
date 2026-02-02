package metrics

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewDBMetrics(t *testing.T) {
	tests := []struct {
		name      string
		poolStats PoolStatsFunc
		cbStatus  CircuitBreakerFunc
		wantErr   bool
	}{
		{
			name: "valid metrics with callbacks",
			poolStats: func() PoolStats {
				return PoolStats{
					TotalConns:    10,
					IdleConns:     5,
					AcquiredConns: 5,
				}
			},
			cbStatus: func() bool { return false },
			wantErr:  false,
		},
		{
			name:      "valid metrics with nil callbacks",
			poolStats: nil,
			cbStatus:  nil,
			wantErr:   false,
		},
		{
			name: "circuit breaker open",
			poolStats: func() PoolStats {
				return PoolStats{TotalConns: 5}
			},
			cbStatus: func() bool { return true },
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			metrics, err := NewDBMetrics(tt.poolStats, tt.cbStatus)
			if tt.wantErr {
				assert.Error(t, err)
				assert.Nil(t, metrics)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, metrics)
			}
		})
	}
}

func TestDBMetrics_RecordQuery(t *testing.T) {
	ctx := context.Background()

	metrics, err := NewDBMetrics(nil, nil)
	require.NoError(t, err)

	// Should not panic when recording
	assert.NotPanics(t, func() {
		metrics.RecordQuery(ctx, "get_user_segmentations", 0.050, true)
		metrics.RecordQuery(ctx, "insert_segmentation", 0.100, false)
	})
}

func TestPoolStats(t *testing.T) {
	stats := PoolStats{
		TotalConns:    25,
		IdleConns:     10,
		AcquiredConns: 15,
	}

	assert.Equal(t, int32(25), stats.TotalConns)
	assert.Equal(t, int32(10), stats.IdleConns)
	assert.Equal(t, int32(15), stats.AcquiredConns)
}

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockCircuitChecker is a test double for circuit breaker state checking.
type mockCircuitChecker struct {
	open bool
}

func (m *mockCircuitChecker) IsCircuitOpen() bool {
	return m.open
}

// mockPinger is a test double for database connectivity checking.
type mockPinger struct {
	latency time.Duration
	err     error
}

func (m *mockPinger) Ping(ctx context.Context) error {
	if m.latency > 0 {
		select {
		case <-time.After(m.latency):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return m.err
}

// mockFeatureFlagStatusChecker is a test double for feature flag status checking.
type mockFeatureFlagStatusChecker struct {
	enabled bool
}

func (m *mockFeatureFlagStatusChecker) IsEnabled() bool {
	return m.enabled
}

func TestHealthHandler_Liveness(t *testing.T) {
	t.Parallel()

	t.Run("returns 200 ok", func(t *testing.T) {
		t.Parallel()
		handler := NewHealthHandler(&mockCircuitChecker{}, &mockPinger{}, nil, 0)

		req := httptest.NewRequest(http.MethodGet, "/health/live", nil)
		rec := httptest.NewRecorder()

		handler.Liveness(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "ok", rec.Body.String())
	})
}

func TestHealthHandler_Readiness(t *testing.T) {
	t.Parallel()

	t.Run("returns 200 when healthy", func(t *testing.T) {
		t.Parallel()
		circuit := &mockCircuitChecker{open: false}
		pool := &mockPinger{err: nil}
		flipt := &mockFeatureFlagStatusChecker{enabled: true}
		handler := NewHealthHandler(circuit, pool, flipt, 5*time.Second)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		handler.Readiness(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)

		var resp ReadinessResponse
		err := json.NewDecoder(rec.Body).Decode(&resp)
		require.NoError(t, err)

		assert.Equal(t, "healthy", resp.Status)
		assert.Equal(t, "closed", resp.CircuitBreaker)
		assert.Equal(t, "enabled", resp.FeatureFlags)
		// Latency should be non-negative (0 is acceptable for fast operations)
		assert.GreaterOrEqual(t, resp.DBLatency, int64(0))
	})

	t.Run("includes disabled feature flags status", func(t *testing.T) {
		t.Parallel()
		circuit := &mockCircuitChecker{open: false}
		pool := &mockPinger{err: nil}
		flipt := &mockFeatureFlagStatusChecker{enabled: false}
		handler := NewHealthHandler(circuit, pool, flipt, 5*time.Second)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		handler.Readiness(rec, req)

		var resp ReadinessResponse
		err := json.NewDecoder(rec.Body).Decode(&resp)
		require.NoError(t, err)

		assert.Equal(t, "disabled", resp.FeatureFlags)
	})

	t.Run("handles nil flipt client", func(t *testing.T) {
		t.Parallel()
		circuit := &mockCircuitChecker{open: false}
		pool := &mockPinger{err: nil}
		handler := NewHealthHandler(circuit, pool, nil, 5*time.Second)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		handler.Readiness(rec, req)

		var resp ReadinessResponse
		err := json.NewDecoder(rec.Body).Decode(&resp)
		require.NoError(t, err)

		assert.Equal(t, "disabled", resp.FeatureFlags)
	})

	t.Run("returns 503 when circuit breaker open", func(t *testing.T) {
		t.Parallel()
		circuit := &mockCircuitChecker{open: true}
		pool := &mockPinger{err: nil}
		handler := NewHealthHandler(circuit, pool, nil, 5*time.Second)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		handler.Readiness(rec, req)

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

		var resp ReadinessResponse
		err := json.NewDecoder(rec.Body).Decode(&resp)
		require.NoError(t, err)

		assert.Equal(t, "unhealthy", resp.Status)
		assert.Equal(t, "open", resp.CircuitBreaker)
		assert.NotEmpty(t, resp.Message)
	})

	t.Run("returns 503 when database ping fails", func(t *testing.T) {
		t.Parallel()
		circuit := &mockCircuitChecker{open: false}
		pool := &mockPinger{err: errors.New("connection refused")} //nolint:err113 // Test error
		handler := NewHealthHandler(circuit, pool, nil, 5*time.Second)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		handler.Readiness(rec, req)

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

		var resp ReadinessResponse
		err := json.NewDecoder(rec.Body).Decode(&resp)
		require.NoError(t, err)

		assert.Equal(t, "unhealthy", resp.Status)
		assert.Contains(t, resp.Message, "database")
	})

	t.Run("returns 503 on context timeout", func(t *testing.T) {
		t.Parallel()
		circuit := &mockCircuitChecker{open: false}
		pool := &mockPinger{latency: 100 * time.Millisecond}
		handler := NewHealthHandler(circuit, pool, nil, 50*time.Millisecond)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		handler.Readiness(rec, req)

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	})

	t.Run("includes database latency in response", func(t *testing.T) {
		t.Parallel()
		circuit := &mockCircuitChecker{open: false}
		pool := &mockPinger{latency: 50 * time.Millisecond}
		handler := NewHealthHandler(circuit, pool, nil, 5*time.Second)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		handler.Readiness(rec, req)

		var resp ReadinessResponse
		err := json.NewDecoder(rec.Body).Decode(&resp)
		require.NoError(t, err)

		// Latency should be at least 50ms
		assert.GreaterOrEqual(t, resp.DBLatency, int64(50))
	})
}

func TestHealthHandler_Legacy(t *testing.T) {
	t.Parallel()

	t.Run("returns 200 when database healthy", func(t *testing.T) {
		t.Parallel()
		pool := &mockPinger{err: nil}
		handler := NewHealthHandler(&mockCircuitChecker{}, pool, nil, 5*time.Second)

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()

		handler.Legacy(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "ok", rec.Body.String())
	})

	t.Run("returns 503 when database unhealthy", func(t *testing.T) {
		t.Parallel()
		pool := &mockPinger{err: errors.New("connection refused")} //nolint:err113 // Test error
		handler := NewHealthHandler(&mockCircuitChecker{}, pool, nil, 5*time.Second)

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()

		handler.Legacy(rec, req)

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	})

	t.Run("returns 503 on timeout", func(t *testing.T) {
		t.Parallel()
		pool := &mockPinger{latency: 100 * time.Millisecond}
		handler := NewHealthHandler(&mockCircuitChecker{}, pool, nil, 50*time.Millisecond)

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()

		handler.Legacy(rec, req)

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	})
}

func TestNewHealthHandler_DefaultTimeout(t *testing.T) {
	t.Parallel()

	// The timeout should default to 5 seconds (we can't directly test the private field,
	// but we can verify behavior through the readiness check)
	pool := &mockPinger{latency: 10 * time.Millisecond}
	handlerWithDefault := NewHealthHandler(&mockCircuitChecker{open: false}, pool, nil, 0)

	req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
	rec := httptest.NewRecorder()

	handlerWithDefault.Readiness(rec, req)

	// Should succeed with default timeout
	assert.Equal(t, http.StatusOK, rec.Code)
}

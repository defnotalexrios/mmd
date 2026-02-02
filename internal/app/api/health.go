package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

// defaultHealthCheckTimeout is the fallback timeout for health checks.
const defaultHealthCheckTimeout = 5 * time.Second

// FeatureFlagStatusChecker checks feature flag system health.
type FeatureFlagStatusChecker interface {
	IsEnabled() bool
}

// HealthHandler handles health check endpoints.
type HealthHandler struct {
	repo    CircuitChecker
	pool    Pinger
	flipt   FeatureFlagStatusChecker
	timeout time.Duration
}

// NewHealthHandler creates a new health handler with the given dependencies and timeout.
// If timeout is 0, defaults to 5 seconds.
// flipt can be nil if feature flags are disabled.
func NewHealthHandler(repo CircuitChecker, pool Pinger, flipt FeatureFlagStatusChecker, timeout time.Duration) *HealthHandler {
	if timeout <= 0 {
		timeout = defaultHealthCheckTimeout
	}
	return &HealthHandler{
		repo:    repo,
		pool:    pool,
		flipt:   flipt,
		timeout: timeout,
	}
}

// Liveness handles GET /health/live.
// Returns 200 if the process is running.
func (h *HealthHandler) Liveness(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte("ok")); err != nil {
		slog.Error("failed to write liveness response", "error", err)
	}
}

// ReadinessResponse represents the detailed readiness check response.
type ReadinessResponse struct {
	Status         string `json:"status"`
	Message        string `json:"message,omitempty"`
	DBLatency      int64  `json:"db_latency_ms,omitempty"`
	CircuitBreaker string `json:"circuit_breaker,omitempty"`
	FeatureFlags   string `json:"feature_flags,omitempty"`
}

// Readiness handles GET /health/ready.
// Returns 200 only if DB is healthy and the circuit breaker is closed.
// Includes database latency for monitoring degradation before failure.
func (h *HealthHandler) Readiness(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Check circuit breaker state first (fast check)
	circuitState := "closed"
	if h.repo.IsCircuitOpen() {
		circuitState = "open"
		slog.Warn("readiness check failed: circuit breaker is open")
		w.WriteHeader(http.StatusServiceUnavailable)
		if err := json.NewEncoder(w).Encode(ReadinessResponse{
			Status:         "unhealthy",
			Message:        "service temporarily unavailable",
			CircuitBreaker: circuitState,
		}); err != nil {
			slog.Error("failed to encode readiness response", "error", err)
		}
		return
	}

	// Check DB connectivity with latency measurement
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()

	start := time.Now()
	err := h.pool.Ping(ctx)
	latency := time.Since(start)

	if err != nil {
		slog.Error("readiness check failed: database ping error",
			"error", err,
			"latency_ms", latency.Milliseconds())
		w.WriteHeader(http.StatusServiceUnavailable)
		if err := json.NewEncoder(w).Encode(ReadinessResponse{
			Status:         "unhealthy",
			Message:        "database connectivity check failed",
			DBLatency:      latency.Milliseconds(),
			CircuitBreaker: circuitState,
		}); err != nil {
			slog.Error("failed to encode readiness response", "error", err)
		}
		return
	}

	// Log slow database responses as warnings (potential degradation)
	if latency > 100*time.Millisecond {
		slog.Warn("readiness check: slow database response",
			"latency_ms", latency.Milliseconds())
	}

	// Determine feature flags status
	featureFlagsStatus := "disabled"
	if h.flipt != nil && h.flipt.IsEnabled() {
		featureFlagsStatus = "enabled"
	}

	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(ReadinessResponse{
		Status:         "healthy",
		DBLatency:      latency.Milliseconds(),
		CircuitBreaker: circuitState,
		FeatureFlags:   featureFlagsStatus,
	}); err != nil {
		slog.Error("failed to encode readiness response", "error", err)
	}
}

// Legacy handles GET /health for backward compatibility.
// Also checks circuit breaker state for consistency with Readiness.
func (h *HealthHandler) Legacy(w http.ResponseWriter, r *http.Request) {
	// Check circuit breaker state first (fast check)
	if h.repo.IsCircuitOpen() {
		slog.Warn("legacy health check failed: circuit breaker is open")
		http.Error(w, "unhealthy: circuit breaker open", http.StatusServiceUnavailable)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()

	start := time.Now()
	err := h.pool.Ping(ctx)
	latency := time.Since(start)

	if err != nil {
		slog.Error("health check failed",
			"error", err,
			"latency_ms", latency.Milliseconds())
		http.Error(w, "unhealthy", http.StatusServiceUnavailable)
		return
	}

	// Log slow responses
	if latency > 100*time.Millisecond {
		slog.Warn("legacy health check: slow database response",
			"latency_ms", latency.Milliseconds())
	}

	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte("ok")); err != nil {
		slog.Error("failed to write health response", "error", err)
	}
}

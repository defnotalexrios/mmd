// Package api provides the HTTP server and middleware for the REST API.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/alexrios/memed/internal/app/api/config"
	"github.com/alexrios/memed/internal/app/api/middleware"
	v1 "github.com/alexrios/memed/internal/app/api/v1"
)

// CircuitChecker checks if the circuit breaker is open.
type CircuitChecker interface {
	IsCircuitOpen() bool
}

// Pinger checks database connectivity.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Server wraps the HTTP server with lifecycle management.
type Server struct {
	httpServer *http.Server
	cfg        config.ServerConfig
}

// ServerSettings holds all dependencies needed to create a Server.
type ServerSettings struct {
	SegmentationHandler *v1.SegmentationHandler
	CircuitChecker      CircuitChecker
	Pool                Pinger
	FliptClient         FeatureFlagStatusChecker
	Config              config.Config
	HTTPMetrics         *HTTPMetrics
}

// NewServer creates a new Server with the given dependencies.
// The context is used to control the lifecycle of background goroutines (e.g., rate limiter cleanup).
func NewServer(ctx context.Context, settings ServerSettings) *Server {
	rateLimiter := middleware.NewRateLimiter(ctx, settings.Config.Resilience)

	mux := http.NewServeMux()

	// API routes with versioning (Accept: application/vnd.memed.v1+json)
	apiMux := http.NewServeMux()
	v1.RegisterRoutes(apiMux, settings.SegmentationHandler)
	mux.Handle("/", middleware.Versioning(apiMux))

	// Health check endpoints
	health := NewHealthHandler(settings.CircuitChecker, settings.Pool, settings.FliptClient, settings.Config.Server.HealthCheckTimeout)
	mux.HandleFunc("GET /health/live", health.Liveness)
	mux.HandleFunc("GET /health/ready", health.Readiness)
	mux.HandleFunc("GET /health", health.Legacy)

	// Profiling endpoints (pprof) - disabled by default for security
	RegisterProfilingRoutes(mux, ProfilingConfig{
		Enabled:    settings.Config.Server.ProfilingEnabled,
		PathPrefix: "/debug/pprof/",
	})

	// Build middleware chain (executed in reverse order):
	// Metrics -> SecurityHeaders -> RequestID -> Recovery -> RequestTimeout -> MaxBodySize -> RateLimiter -> mux
	handler := rateLimiter.Middleware(mux)
	handler = middleware.MaxBodySize(settings.Config.Server.MaxBodySize)(handler)
	handler = middleware.RequestTimeout(settings.Config.Server.RequestTimeout)(handler)
	handler = middleware.Recovery(handler)
	handler = middleware.RequestID(handler)
	handler = middleware.SecurityHeaders(handler)
	if settings.HTTPMetrics != nil {
		handler = settings.HTTPMetrics.Middleware(handler)
	}

	addr := fmt.Sprintf("%s:%s", settings.Config.Server.Host, settings.Config.Server.Port)

	return &Server{
		httpServer: &http.Server{
			Addr:         addr,
			Handler:      handler,
			ReadTimeout:  settings.Config.Server.ReadTimeout,
			WriteTimeout: settings.Config.Server.WriteTimeout,
			IdleTimeout:  settings.Config.Server.IdleTimeout,
		},
		cfg: settings.Config.Server,
	}
}

// Start starts the HTTP server and blocks until the context is canceled.
// It handles graceful shutdown when the context is done.
func (s *Server) Start(ctx context.Context) error {
	// Graceful shutdown goroutine
	go func() {
		<-ctx.Done()
		slog.Info("shutting down server")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := s.httpServer.Shutdown(shutdownCtx); err != nil {
			slog.Error("server shutdown error", "error", err)
		}
	}()

	slog.Info("starting server",
		"addr", s.httpServer.Addr,
		"request_timeout", s.cfg.RequestTimeout,
		"max_body_size", s.cfg.MaxBodySize)

	if err := s.httpServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("server error: %w", err)
	}

	return nil
}

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alexrios/memed/internal/app/api"
	"github.com/alexrios/memed/internal/app/api/config"
	"github.com/alexrios/memed/internal/app/api/flipt"
	v1 "github.com/alexrios/memed/internal/app/api/v1"
	"github.com/alexrios/memed/internal/domain/segmentation"
	"github.com/alexrios/memed/internal/extensions/otel"
	"github.com/alexrios/memed/internal/gateways/cache"
	"github.com/alexrios/memed/internal/gateways/pg"
	"github.com/alexrios/memed/internal/gateways/pg/metrics"
)

func main() {
	// Set up structured logging first
	_ = otel.SetupLogger(otel.LoggerConfig{})

	if err := run(); err != nil {
		slog.Error("failed to start server", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	// Set up observability (OpenTelemetry)
	otelProvider, err := otel.Setup(ctx, otel.Config{
		ServiceName:    cfg.Observability.ServiceName,
		ServiceVersion: cfg.Observability.ServiceVersion,
		Endpoint:       cfg.Observability.Endpoint,
		Enabled:        cfg.Observability.Enabled,
	})
	if err != nil {
		return fmt.Errorf("observability setup: %w", err)
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		if err := otelProvider.Shutdown(shutdownCtx); err != nil {
			slog.Error("otel shutdown error", "error", err)
		}
	}()

	// Set the default logger to export to OTLP when enabled
	slog.SetDefault(otelProvider.Logger)

	pool, err := pg.NewPool(ctx, cfg.PoolConfig())
	if err != nil {
		return fmt.Errorf("database setup: %w", err)
	}
	defer pool.Close()

	// Set up HTTP metrics
	httpMetrics, err := api.NewHTTPMetrics()
	if err != nil {
		return fmt.Errorf("http metrics setup: %w", err)
	}

	// Set up DB metrics first (metrics first pattern)
	poolStatsFunc := func() metrics.PoolStats {
		stat := pool.Stat()
		return metrics.PoolStats{
			TotalConns:    stat.TotalConns(),
			IdleConns:     stat.IdleConns(),
			AcquiredConns: stat.AcquiredConns(),
		}
	}
	dbMetrics, err := metrics.NewDBMetrics(poolStatsFunc, nil)
	if err != nil {
		return fmt.Errorf("db metrics setup: %w", err)
	}

	// Set up business metrics
	businessMetrics, err := segmentation.NewBusinessMetrics()
	if err != nil {
		return fmt.Errorf("business metrics setup: %w", err)
	}

	// Set up Flipt metrics
	fliptMetrics, err := flipt.NewMetrics()
	if err != nil {
		return fmt.Errorf("flipt metrics setup: %w", err)
	}

	// Set up Flipt feature flag client
	fliptClient, err := flipt.New(ctx, flipt.Config{
		Enabled:        cfg.Flipt.Enabled,
		Addr:           cfg.Flipt.Addr,
		Namespace:      cfg.Flipt.Namespace,
		UpdateInterval: cfg.Flipt.UpdateInterval,
	}, fliptMetrics)
	if err != nil {
		// Flipt was enabled but failed to initialize - this is a configuration error.
		// Fail fast so operators can detect and fix the issue.
		return fmt.Errorf("flipt client setup: %w", err)
	}
	defer func() { _ = fliptClient.Close(ctx) }()

	// Log the Flipt client status for observability
	status, initErr := fliptClient.Status()
	slog.Info("flipt client initialized", "status", status.String())
	if initErr != nil {
		slog.Warn("flipt init error stored for diagnostics", "error", initErr)
	}

	// Set up Redis cache (nil if disabled)
	var cacheClient segmentation.Cache
	if cfg.Redis.Enabled {
		redisCache, err := cache.NewRedis(cache.RedisConfig{
			Addr:     cfg.Redis.Addr,
			Password: cfg.Redis.Password,
			DB:       cfg.Redis.DB,
			Timeout:  2 * time.Second,
		})
		if err != nil {
			slog.Warn("redis cache setup failed, continuing without cache", "error", err)
		} else {
			cacheClient = redisCache
			defer func() { _ = redisCache.Close() }()
		}
	} else {
		slog.Info("redis cache disabled")
	}

	// Wire up: GetUserSegmentationsRelationalRepository → (Cache + Feature Flags) → GetUserSegmentationsUsecase → Handler
	repo := pg.NewSegmentationRepository(pool, cfg.PgResilienceConfig(), dbMetrics)

	// Register circuit breaker callback now that repo exists (metrics first pattern)
	dbMetrics.RegisterCircuitBreaker(repo.IsCircuitOpen)

	// Use cached usecase with feature flag support
	keyGen := cache.NewKeyGenerator()
	usecase := segmentation.NewCachedUsecase(repo, cacheClient, fliptClient, keyGen, cfg.Redis.TTL, businessMetrics)

	handler := v1.NewSegmentationHandler(usecase, cfg.Pagination, businessMetrics)

	server := api.NewServer(ctx, api.ServerSettings{
		SegmentationHandler: handler,
		CircuitChecker:      repo,
		Pool:                pool,
		FliptClient:         fliptClient,
		Config:              cfg,
		HTTPMetrics:         httpMetrics,
	})

	return server.Start(ctx)
}

// Package flipt provides a client for the Flipt feature flag service.
package flipt

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	flipt "go.flipt.io/flipt-client"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const instrumentationName = "github.com/alexrios/memed/internal/app/api/flipt"

// InitStatus indicates why the Flipt client is in its current state.
type InitStatus int

const (
	// InitStatusDisabled means the user set Enabled: false in configuration.
	InitStatusDisabled InitStatus = iota
	// InitStatusOK means the client connected successfully.
	InitStatusOK
	// InitStatusFailed means initialization failed (connection error, invalid config, etc.).
	InitStatusFailed
)

// String returns a human-readable description of the InitStatus.
func (s InitStatus) String() string {
	switch s {
	case InitStatusDisabled:
		return "disabled"
	case InitStatusOK:
		return "ok"
	case InitStatusFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// Config holds Flipt client configuration.
type Config struct {
	Enabled        bool
	Addr           string        // e.g., "http://localhost:8081"
	Namespace      string        // e.g., "default"
	UpdateInterval time.Duration // How often to sync flag state (default: 30s)
}

// Metrics holds the OpenTelemetry metrics instruments for Flipt operations.
type Metrics struct {
	evaluations     metric.Int64Counter
	evalErrors      metric.Int64Counter
	evalDuration    metric.Float64Histogram
	clientInitTotal metric.Int64Counter
}

// NewMetrics creates new Flipt metrics instruments.
func NewMetrics() (*Metrics, error) {
	meter := otel.Meter(instrumentationName)

	evaluations, err := meter.Int64Counter(
		"flipt.evaluations.total",
		metric.WithDescription("Total number of feature flag evaluations"),
		metric.WithUnit("{evaluation}"),
	)
	if err != nil {
		return nil, fmt.Errorf("creating evaluations counter: %w", err)
	}

	evalErrors, err := meter.Int64Counter(
		"flipt.evaluations.errors.total",
		metric.WithDescription("Total number of feature flag evaluation errors"),
		metric.WithUnit("{error}"),
	)
	if err != nil {
		return nil, fmt.Errorf("creating eval errors counter: %w", err)
	}

	evalDuration, err := meter.Float64Histogram(
		"flipt.evaluation.duration",
		metric.WithDescription("Feature flag evaluation duration in seconds"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.00001, 0.00005, 0.0001, 0.0005, 0.001, 0.005, 0.01),
	)
	if err != nil {
		return nil, fmt.Errorf("creating eval duration histogram: %w", err)
	}

	clientInitTotal, err := meter.Int64Counter(
		"flipt.client.init.total",
		metric.WithDescription("Total number of Flipt client initialization attempts"),
		metric.WithUnit("{attempt}"),
	)
	if err != nil {
		return nil, fmt.Errorf("creating client init counter: %w", err)
	}

	return &Metrics{
		evaluations:     evaluations,
		evalErrors:      evalErrors,
		evalDuration:    evalDuration,
		clientInitTotal: clientInitTotal,
	}, nil
}

// Client wraps the official Flipt client-side SDK.
// It fetches flag state on initialization and evaluates locally without network calls.
type Client struct {
	config     Config
	client     *flipt.Client
	initStatus InitStatus
	initError  error // Stored for diagnostics via Status()
	metrics    *Metrics
}

// Status returns the initialization status and any error that occurred during init.
// This allows callers to distinguish between intentionally disabled and failed initialization.
func (c *Client) Status() (InitStatus, error) {
	return c.initStatus, c.initError
}

// New creates a new Flipt client using the official SDK.
// The SDK fetches flag state on init and syncs periodically in the background.
//
// Returns an error if initialization fails. The returned client will have
// InitStatusFailed and will operate in a disabled state (all flags return false).
// Use Status() to check the client state and retrieve any init error for diagnostics.
func New(ctx context.Context, config Config, metrics *Metrics) (*Client, error) {
	if !config.Enabled {
		slog.Info("flipt client disabled")
		return &Client{
			config:     config,
			initStatus: InitStatusDisabled,
			metrics:    metrics,
		}, nil
	}

	// Set defaults
	if config.Namespace == "" {
		config.Namespace = "default"
	}
	if config.UpdateInterval == 0 {
		config.UpdateInterval = 30 * time.Second
	}

	// Record init attempt
	if metrics != nil {
		metrics.clientInitTotal.Add(ctx, 1, metric.WithAttributes(
			attribute.String("addr", config.Addr),
			attribute.String("namespace", config.Namespace),
		))
	}

	// Initialize the official Flipt client-side SDK
	// This fetches flag state and evaluates locally (no network calls per evaluation)
	client, err := flipt.NewClient(
		ctx,
		flipt.WithURL(config.Addr),
		flipt.WithNamespace(config.Namespace),
		flipt.WithUpdateInterval(config.UpdateInterval),
		flipt.WithFetchMode(flipt.FetchModePolling),
		flipt.WithErrorStrategy(flipt.ErrorStrategyFail),
		flipt.WithRequestTimeout(5*time.Second),
	)
	if err != nil {
		slog.Error("flipt client initialization failed", "error", err, "addr", config.Addr)
		return &Client{
			config:     Config{Enabled: false},
			initStatus: InitStatusFailed,
			initError:  err,
			metrics:    metrics,
		}, fmt.Errorf("flipt client init: %w", err)
	}

	slog.Info("flipt client connected",
		"addr", config.Addr,
		"namespace", config.Namespace,
		"update_interval", config.UpdateInterval,
	)

	return &Client{
		config:     config,
		client:     client,
		initStatus: InitStatusOK,
		metrics:    metrics,
	}, nil
}

// Close releases resources held by the Flipt client.
// Must be called to prevent memory leaks.
func (c *Client) Close(ctx context.Context) error {
	if c.client != nil {
		return c.client.Close(ctx)
	}
	return nil
}

// IsEnabled returns true if the Flipt client is enabled and initialized.
func (c *Client) IsEnabled() bool {
	return c.config.Enabled && c.client != nil
}

// IsEnabledForUser checks if a feature flag is enabled for a specific user.
// Evaluation happens locally using cached flag state (no network call).
func (c *Client) IsEnabledForUser(ctx context.Context, flagKey string, userID int32) bool {
	if !c.IsEnabled() {
		return false
	}

	start := time.Now()
	result, err := c.client.EvaluateBoolean(ctx, &flipt.EvaluationRequest{
		FlagKey:  flagKey,
		EntityID: fmt.Sprintf("%d", userID),
		Context:  map[string]string{},
	})
	duration := time.Since(start).Seconds()

	attrs := []attribute.KeyValue{
		attribute.String("flag_key", flagKey),
	}

	if err != nil {
		// Log at Warn level so operators can detect unknown/misconfigured flags in production
		slog.Warn("flipt: evaluation failed", "flag", flagKey, "user_id", userID, "error", err)
		if c.metrics != nil {
			c.metrics.evalErrors.Add(ctx, 1, metric.WithAttributes(attrs...))
			c.metrics.evaluations.Add(ctx, 1, metric.WithAttributes(
				append(attrs, attribute.Bool("success", false), attribute.Bool("result", false))...,
			))
			c.metrics.evalDuration.Record(ctx, duration, metric.WithAttributes(attrs...))
		}
		return false
	}

	if c.metrics != nil {
		c.metrics.evaluations.Add(ctx, 1, metric.WithAttributes(
			append(attrs, attribute.Bool("success", true), attribute.Bool("result", result.Enabled))...,
		))
		c.metrics.evalDuration.Record(ctx, duration, metric.WithAttributes(attrs...))
	}

	return result.Enabled
}

// IsFlagEnabled checks if a specific feature flag is enabled globally.
// For user-specific rollouts, use IsEnabledForUser instead.
//
// This method is useful for flags that don't depend on user context,
// such as system-wide feature toggles or operational flags.
func (c *Client) IsFlagEnabled(ctx context.Context, flagKey string) bool {
	if !c.IsEnabled() {
		return false
	}

	start := time.Now()
	// Use empty entity for global check
	result, err := c.client.EvaluateBoolean(ctx, &flipt.EvaluationRequest{
		FlagKey:  flagKey,
		EntityID: "",
		Context:  map[string]string{},
	})
	duration := time.Since(start).Seconds()

	attrs := []attribute.KeyValue{
		attribute.String("flag_key", flagKey),
	}

	if err != nil {
		// Log at Warn level so operators can detect unknown/misconfigured flags in production
		slog.Warn("flipt: evaluation failed", "flag", flagKey, "error", err)
		if c.metrics != nil {
			c.metrics.evalErrors.Add(ctx, 1, metric.WithAttributes(attrs...))
			c.metrics.evaluations.Add(ctx, 1, metric.WithAttributes(
				append(attrs, attribute.Bool("success", false), attribute.Bool("result", false))...,
			))
			c.metrics.evalDuration.Record(ctx, duration, metric.WithAttributes(attrs...))
		}
		return false
	}

	if c.metrics != nil {
		c.metrics.evaluations.Add(ctx, 1, metric.WithAttributes(
			append(attrs, attribute.Bool("success", true), attribute.Bool("result", result.Enabled))...,
		))
		c.metrics.evalDuration.Record(ctx, duration, metric.WithAttributes(attrs...))
	}

	return result.Enabled
}

// Common feature flag keys are defined in the domain packages that use them.
// For example, FlagEnableRedisCache is defined in internal/domain/segmentation.

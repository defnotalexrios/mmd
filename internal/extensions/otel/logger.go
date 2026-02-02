// Package otel provides OpenTelemetry setup and configuration for the application.
package otel

import (
	"log/slog"
	"os"
	"strings"
)

// LoggerConfig holds configuration for the logger.
type LoggerConfig struct {
	// Format is either "json" or "text". Defaults to "text" if empty.
	Format string
	// Level is one of "debug", "info", "warn", "error". Defaults to "info" if empty.
	Level string
}

// SetupLogger configures the default slog logger.
// Returns the configured logger.
func SetupLogger(cfg LoggerConfig) *slog.Logger {
	format := strings.ToLower(cfg.Format)
	if format == "" {
		format = "text"
	}

	levelStr := strings.ToLower(cfg.Level)
	if levelStr == "" {
		levelStr = "info"
	}

	var level slog.Level
	switch levelStr {
	case "debug":
		level = slog.LevelDebug
	case "info":
		level = slog.LevelInfo
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	switch format {
	case "json":
		handler = slog.NewJSONHandler(os.Stderr, opts)
	default:
		handler = slog.NewTextHandler(os.Stderr, opts)
	}

	logger := slog.New(handler)
	slog.SetDefault(logger)
	return logger
}

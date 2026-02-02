package otel

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetup_Disabled(t *testing.T) {
	ctx := context.Background()
	cfg := Config{
		Enabled:        false,
		ServiceName:    "test-service",
		ServiceVersion: "1.0.0",
		Endpoint:       "localhost:4318",
	}

	provider, err := Setup(ctx, cfg)
	require.NoError(t, err)
	require.NotNil(t, provider)
	assert.NotNil(t, provider.Logger)

	// Shutdown should not fail when disabled
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = provider.Shutdown(ctx)
	assert.NoError(t, err)
}

func TestProvider_Shutdown_MultipleCalls(t *testing.T) {
	ctx := context.Background()
	cfg := Config{
		Enabled: false, // Disabled to avoid network calls
	}

	provider, err := Setup(ctx, cfg)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// First shutdown
	err = provider.Shutdown(ctx)
	assert.NoError(t, err)

	// Second shutdown should not panic (idempotent)
	err = provider.Shutdown(ctx)
	assert.NoError(t, err)
}

func TestConfig_Validation(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{
			name: "valid config disabled",
			cfg: Config{
				Enabled: false,
			},
			wantErr: false,
		},
		{
			name: "enabled with empty endpoint",
			cfg: Config{
				Enabled:        true,
				ServiceName:    "test",
				ServiceVersion: "1.0.0",
				Endpoint:       "",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			provider, err := Setup(ctx, tt.cfg)
			if tt.wantErr {
				assert.Error(t, err)
				assert.Nil(t, provider)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, provider)
				_ = provider.Shutdown(ctx)
			}
		})
	}
}

func TestSetupLogger(t *testing.T) {
	tests := []struct {
		name          string
		cfg           LoggerConfig
		expectedLevel slog.Level
	}{
		{
			name:          "defaults to text and info",
			cfg:           LoggerConfig{},
			expectedLevel: slog.LevelInfo,
		},
		{
			name:          "json format debug level",
			cfg:           LoggerConfig{Format: "json", Level: "debug"},
			expectedLevel: slog.LevelDebug,
		},
		{
			name:          "warn level",
			cfg:           LoggerConfig{Level: "warn"},
			expectedLevel: slog.LevelWarn,
		},
		{
			name:          "warning alias",
			cfg:           LoggerConfig{Level: "warning"},
			expectedLevel: slog.LevelWarn,
		},
		{
			name:          "error level",
			cfg:           LoggerConfig{Level: "error"},
			expectedLevel: slog.LevelError,
		},
		{
			name:          "invalid level defaults to info",
			cfg:           LoggerConfig{Level: "invalid"},
			expectedLevel: slog.LevelInfo,
		},
		{
			name:          "case insensitive",
			cfg:           LoggerConfig{Format: "JSON", Level: "DEBUG"},
			expectedLevel: slog.LevelDebug,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := SetupLogger(tt.cfg)
			require.NotNil(t, logger)
			assert.True(t, logger.Enabled(context.Background(), tt.expectedLevel))
		})
	}
}

package flipt

import (
	"context"
	"errors"
	"testing"
)

func TestNew_Disabled(t *testing.T) {
	ctx := context.Background()

	client, err := New(ctx, Config{Enabled: false}, nil)
	if err != nil {
		t.Fatalf("expected no error for disabled client, got: %v", err)
	}

	if client.IsEnabled() {
		t.Error("expected IsEnabled() to return false for disabled client")
	}

	status, initErr := client.Status()
	if status != InitStatusDisabled {
		t.Errorf("expected InitStatusDisabled, got: %v", status)
	}
	if initErr != nil {
		t.Errorf("expected no init error, got: %v", initErr)
	}
}

func TestNew_DisabledWithMetrics(t *testing.T) {
	ctx := context.Background()

	metrics, err := NewMetrics()
	if err != nil {
		t.Fatalf("failed to create metrics: %v", err)
	}

	client, err := New(ctx, Config{Enabled: false}, metrics)
	if err != nil {
		t.Fatalf("expected no error for disabled client with metrics, got: %v", err)
	}

	if client.IsEnabled() {
		t.Error("expected IsEnabled() to return false for disabled client")
	}
}

func TestInitStatus_String(t *testing.T) {
	tests := []struct {
		status   InitStatus
		expected string
	}{
		{InitStatusDisabled, "disabled"},
		{InitStatusOK, "ok"},
		{InitStatusFailed, "failed"},
		{InitStatus(99), "unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.expected, func(t *testing.T) {
			if got := tc.status.String(); got != tc.expected {
				t.Errorf("expected %q, got %q", tc.expected, got)
			}
		})
	}
}

func TestIsEnabledForUser_ClientDisabled(t *testing.T) {
	ctx := context.Background()

	client, _ := New(ctx, Config{Enabled: false}, nil)

	// Should return false when client is disabled
	result := client.IsEnabledForUser(ctx, "any-flag", 12345)
	if result {
		t.Error("expected IsEnabledForUser to return false when client is disabled")
	}
}

func TestIsFlagEnabled_ClientDisabled(t *testing.T) {
	ctx := context.Background()

	client, _ := New(ctx, Config{Enabled: false}, nil)

	// Should return false when client is disabled
	result := client.IsFlagEnabled(ctx, "any-flag")
	if result {
		t.Error("expected IsFlagEnabled to return false when client is disabled")
	}
}

func TestClose_NilClient(t *testing.T) {
	ctx := context.Background()

	// Create disabled client (has nil internal client)
	client, _ := New(ctx, Config{Enabled: false}, nil)

	// Close should not panic on nil client
	err := client.Close(ctx)
	if err != nil {
		t.Errorf("expected no error closing nil client, got: %v", err)
	}
}

func TestClose_NilClientPointer(t *testing.T) {
	ctx := context.Background()

	// Test with a manually constructed client with nil internal client
	client := &Client{
		config:     Config{Enabled: false},
		client:     nil,
		initStatus: InitStatusDisabled,
	}

	// Close should not panic
	err := client.Close(ctx)
	if err != nil {
		t.Errorf("expected no error closing nil client, got: %v", err)
	}
}

func TestIsEnabled_NilClient(t *testing.T) {
	// Test with manually constructed client
	client := &Client{
		config:     Config{Enabled: true}, // Enabled in config but nil client
		client:     nil,
		initStatus: InitStatusFailed,
	}

	// Should return false because client is nil even though config says enabled
	if client.IsEnabled() {
		t.Error("expected IsEnabled() to return false when internal client is nil")
	}
}

func TestNewMetrics(t *testing.T) {
	metrics, err := NewMetrics()
	if err != nil {
		t.Fatalf("failed to create metrics: %v", err)
	}

	if metrics.evaluations == nil {
		t.Error("evaluations counter should not be nil")
	}
	if metrics.evalErrors == nil {
		t.Error("evalErrors counter should not be nil")
	}
	if metrics.evalDuration == nil {
		t.Error("evalDuration histogram should not be nil")
	}
	if metrics.clientInitTotal == nil {
		t.Error("clientInitTotal counter should not be nil")
	}
}

func TestStatus_FailedInit(t *testing.T) {
	// Simulate a failed init by manually constructing client
	expectedErr := context.DeadlineExceeded
	client := &Client{
		config:     Config{Enabled: false},
		initStatus: InitStatusFailed,
		initError:  expectedErr,
	}

	status, err := client.Status()
	if status != InitStatusFailed {
		t.Errorf("expected InitStatusFailed, got: %v", status)
	}
	if !errors.Is(err, expectedErr) {
		t.Errorf("expected error %v, got: %v", expectedErr, err)
	}
}

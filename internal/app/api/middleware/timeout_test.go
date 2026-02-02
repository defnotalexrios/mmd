package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRequestTimeout_HandlerCompletesAfterTimeout(t *testing.T) {
	// Handler sleeps longer than timeout
	// Verify no panic occurs when handler tries to write after timeout
	timeout := 50 * time.Millisecond
	handlerSleep := 200 * time.Millisecond

	handlerCompleted := make(chan struct{})

	handler := RequestTimeout(timeout)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Simulate slow handler that exceeds timeout
		// Wait for the full sleep duration to ensure timeout fires first
		time.Sleep(handlerSleep)

		// Attempt to write after timeout - should not panic
		// The timeout wrapper should suppress these writes
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("late response"))
		close(handlerCompleted)
	}))

	req := httptest.NewRequest(http.MethodGet, "/slow", nil)
	rec := httptest.NewRecorder()

	// This should not panic even if handler writes after timeout
	handler.ServeHTTP(rec, req)

	// Wait for handler goroutine to finish
	<-handlerCompleted

	// The key assertions:
	// 1. No panic occurred (test would fail if panic)
	// 2. Handler goroutine completed (we got here)

	// Verify the response - should be 504 Gateway Timeout
	// The timeout middleware writes to the underlying ResponseWriter
	if rec.Code != http.StatusGatewayTimeout {
		t.Errorf("got status %d, expected %d", rec.Code, http.StatusGatewayTimeout)
	}

	// Response should contain timeout error
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("Content-Type = %s, expected application/json", rec.Header().Get("Content-Type"))
	}

	// Body should NOT contain the late handler response
	body := rec.Body.String()
	if body == "late response" {
		t.Error("late response should not have been written")
	}
}

func TestRequestTimeout_HandlerWritesBeforeTimeout(t *testing.T) {
	timeout := 100 * time.Millisecond

	handler := RequestTimeout(timeout)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fast response"))
	}))

	req := httptest.NewRequest(http.MethodGet, "/fast", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("got status %d, expected %d", rec.Code, http.StatusOK)
	}

	if rec.Body.String() != "fast response" {
		t.Errorf("body = %s, expected 'fast response'", rec.Body.String())
	}
}

func TestRequestTimeout_PartialWriteBeforeTimeout(t *testing.T) {
	// Test when handler starts writing before timeout but doesn't finish
	timeout := 50 * time.Millisecond

	handlerCompleted := make(chan struct{})

	handler := RequestTimeout(timeout)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Write some data before timeout
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))

		// Then sleep past the timeout
		time.Sleep(100 * time.Millisecond)

		// Try to write more - should not panic, but may be ignored
		_, _ = w.Write([]byte(" more data"))
		close(handlerCompleted)
	}))

	req := httptest.NewRequest(http.MethodGet, "/partial", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	<-handlerCompleted

	// Handler started writing, so we get 200 (not 504)
	if rec.Code != http.StatusOK {
		t.Errorf("got status %d, expected %d", rec.Code, http.StatusOK)
	}
}

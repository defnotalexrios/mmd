package api

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alexrios/memed/internal/app/api/middleware"
)

// TestGracefulShutdown verifies that the server shuts down gracefully.
// It tests that:
// 1. In-flight requests complete during shutdown
// 2. New connections are rejected after shutdown starts
// 3. The server stops accepting requests after shutdown completes
func TestGracefulShutdown(t *testing.T) {
	// Create a handler that takes 100ms to respond
	slowHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte("done")); err != nil {
			t.Logf("write error: %v", err)
		}
	})

	// Wrap with recovery middleware like the real server
	handler := middleware.Recovery(slowHandler)

	// Create a test server
	server := httptest.NewServer(handler)
	defer server.Close()

	// Track results
	var wg sync.WaitGroup
	var inflightResult, newResult int

	// Start an in-flight request before shutdown
	wg.Add(1)
	go func() {
		defer wg.Done()
		resp, err := http.Get(server.URL) //nolint:gosec // test server URL
		if err != nil {
			t.Logf("in-flight request error: %v", err)
			inflightResult = -1
			return
		}
		defer func() { _ = resp.Body.Close() }()
		inflightResult = resp.StatusCode
	}()

	// Give the request time to start
	time.Sleep(10 * time.Millisecond)

	// Close the server (simulates graceful shutdown)
	server.Close()

	// Try a new request after shutdown started
	resp, err := http.Get(server.URL) //nolint:gosec // test server URL
	if err != nil {
		// Expected: connection refused after server closed
		newResult = -1
	} else {
		defer func() { _ = resp.Body.Close() }()
		newResult = resp.StatusCode
	}

	// Wait for in-flight request to complete
	wg.Wait()

	// Verify in-flight request completed successfully
	if inflightResult != http.StatusOK {
		t.Errorf("in-flight request: got %d, want %d", inflightResult, http.StatusOK)
	}

	// Verify new request was rejected
	if newResult != -1 {
		t.Errorf("new request should have been rejected, got status %d", newResult)
	}
}

// TestServerStartContextCancellation verifies that canceling the context
// triggers a graceful shutdown.
func TestServerStartContextCancellation(t *testing.T) {
	// Create a context we can cancel
	ctx, cancel := context.WithCancel(context.Background())

	// Track if shutdown log was produced (mock via handler)
	shutdownStarted := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Check if we're in shutdown
		select {
		case <-ctx.Done():
			close(shutdownStarted)
		default:
		}
		w.WriteHeader(http.StatusOK)
	})

	// Create a real http.Server to test shutdown behavior
	server := &http.Server{
		Addr:              "127.0.0.1:0",
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second, // Prevent Slowloris
	}

	// Start server in background
	serverErr := make(chan error, 1)
	go func() {
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
		close(serverErr)
	}()

	// Give server time to start
	time.Sleep(50 * time.Millisecond)

	// Start shutdown goroutine (mimics our server.Start behavior)
	go func() {
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutdownCancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			t.Logf("shutdown error: %v", err)
		}
	}()

	// Cancel context to trigger shutdown
	cancel()

	// Wait for server to stop
	select {
	case err := <-serverErr:
		if err != nil {
			t.Errorf("server error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("server did not shut down within timeout")
	}
}

// TestShutdownDrainsConnections verifies that in-flight requests
// complete before the server fully stops using a real http.Server.
func TestShutdownDrainsConnections(t *testing.T) {
	requestStarted := make(chan struct{})
	requestCanFinish := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(requestStarted)
		<-requestCanFinish // Wait for signal to finish
		w.WriteHeader(http.StatusOK)
		if _, err := io.WriteString(w, "completed"); err != nil {
			t.Logf("write error: %v", err)
		}
	})

	// Use a real http.Server to test proper Shutdown behavior
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second, // Prevent Slowloris
	}
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			t.Logf("serve error: %v", err)
		}
	}()

	url := "http://" + listener.Addr().String()

	// Start a request that will block
	var requestResult int
	var requestBody string
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		resp, err := http.Get(url) //nolint:gosec // test server URL
		if err != nil {
			requestResult = -1
			return
		}
		defer func() { _ = resp.Body.Close() }()
		requestResult = resp.StatusCode
		body, _ := io.ReadAll(resp.Body)
		requestBody = string(body)
	}()

	// Wait for request to start processing
	<-requestStarted

	// Start graceful shutdown while request is in progress
	// This should allow the in-flight request to complete
	shutdownDone := make(chan struct{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Logf("shutdown error: %v", err)
		}
		close(shutdownDone)
	}()

	// Give shutdown a moment to start
	time.Sleep(10 * time.Millisecond)

	// Allow the request to complete
	close(requestCanFinish)

	// Wait for both request and shutdown to finish
	<-requestDone
	<-shutdownDone

	// Verify the in-flight request completed successfully
	if requestResult != http.StatusOK {
		t.Errorf("in-flight request status: got %d, want %d", requestResult, http.StatusOK)
	}
	if requestBody != "completed" {
		t.Errorf("in-flight request body: got %q, want %q", requestBody, "completed")
	}
}

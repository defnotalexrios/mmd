package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alexrios/memed/internal/app/api/config"
)

func TestRateLimiter_BlocksExcessRequests(t *testing.T) {
	cfg := config.ResilienceConfig{
		RateLimitRPS:   1,
		RateLimitBurst: 1,
	}
	rl := NewRateLimiterWithTTL(context.Background(), cfg, time.Hour) // Long TTL to avoid cleanup during test

	handler := rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// First request should pass
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.168.1.1:12345"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("first request: got status %d, expected %d", rec.Code, http.StatusOK)
	}

	// Second request from same IP should be rate limited
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("second request: got status %d, expected %d", rec.Code, http.StatusTooManyRequests)
	}

	if rec.Header().Get("Retry-After") != "1" {
		t.Errorf("Retry-After header = %s, expected 1", rec.Header().Get("Retry-After"))
	}
}

func TestRateLimiter_DifferentIPsGetSeparateBuckets(t *testing.T) {
	cfg := config.ResilienceConfig{
		RateLimitRPS:   1,
		RateLimitBurst: 1,
	}
	rl := NewRateLimiterWithTTL(context.Background(), cfg, time.Hour)

	handler := rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// First IP exhausts its bucket
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "192.168.1.1:12345"

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req1)
	if rec.Code != http.StatusOK {
		t.Errorf("IP1 first request: got status %d, expected %d", rec.Code, http.StatusOK)
	}

	// IP1 is now rate limited
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req1)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("IP1 second request: got status %d, expected %d", rec.Code, http.StatusTooManyRequests)
	}

	// Different IP should still be able to make requests
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "10.0.0.1:54321"

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req2)
	if rec.Code != http.StatusOK {
		t.Errorf("IP2 first request: got status %d, expected %d", rec.Code, http.StatusOK)
	}

	// Verify we have 2 tracked clients
	if count := rl.ClientCount(); count != 2 {
		t.Errorf("client count = %d, expected 2", count)
	}
}

func TestRateLimiter_SameIPSharesBucket(t *testing.T) {
	cfg := config.ResilienceConfig{
		RateLimitRPS:   1,
		RateLimitBurst: 2, // Allow 2 requests burst
	}
	rl := NewRateLimiterWithTTL(context.Background(), cfg, time.Hour)

	handler := rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Same IP, different ports (simulating multiple connections)
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "192.168.1.1:12345"

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "192.168.1.1:54321" // Same IP, different port

	// First request uses 1 token
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req1)
	if rec.Code != http.StatusOK {
		t.Errorf("request 1: got status %d, expected %d", rec.Code, http.StatusOK)
	}

	// Second request from same IP (different port) uses another token
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req2)
	if rec.Code != http.StatusOK {
		t.Errorf("request 2: got status %d, expected %d", rec.Code, http.StatusOK)
	}

	// Third request should be rate limited (bucket exhausted for this IP)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req1)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("request 3: got status %d, expected %d", rec.Code, http.StatusTooManyRequests)
	}

	// Should only track 1 client (same IP)
	if count := rl.ClientCount(); count != 1 {
		t.Errorf("client count = %d, expected 1", count)
	}
}

func TestExtractClientIP_TrustProxy(t *testing.T) {
	cfg := config.ResilienceConfig{
		RateLimitRPS:   1,
		RateLimitBurst: 1,
		TrustProxy:     true,
	}
	rl := NewRateLimiterWithTTL(context.Background(), cfg, time.Hour)

	tests := []struct {
		name       string
		xff        string
		xRealIP    string
		remoteAddr string
		expected   string
	}{
		{
			name:       "single IP in X-Forwarded-For",
			xff:        "203.0.113.195",
			remoteAddr: "10.0.0.1:12345",
			expected:   "203.0.113.195",
		},
		{
			name:       "multiple IPs in X-Forwarded-For",
			xff:        "203.0.113.195, 70.41.3.18, 150.172.238.178",
			remoteAddr: "10.0.0.1:12345",
			expected:   "203.0.113.195",
		},
		{
			name:       "X-Real-IP takes precedence if no X-Forwarded-For",
			xRealIP:    "198.51.100.178",
			remoteAddr: "10.0.0.1:12345",
			expected:   "198.51.100.178",
		},
		{
			name:       "X-Forwarded-For takes precedence over X-Real-IP",
			xff:        "203.0.113.195",
			xRealIP:    "198.51.100.178",
			remoteAddr: "10.0.0.1:12345",
			expected:   "203.0.113.195",
		},
		{
			name:       "fallback to RemoteAddr",
			remoteAddr: "192.168.1.1:12345",
			expected:   "192.168.1.1",
		},
		{
			name:       "RemoteAddr without port",
			remoteAddr: "192.168.1.1",
			expected:   "192.168.1.1",
		},
		{
			name:       "X-Forwarded-For with spaces",
			xff:        "  203.0.113.195  ,  70.41.3.18  ",
			remoteAddr: "10.0.0.1:12345",
			expected:   "203.0.113.195",
		},
		{
			name:       "IPv6 in RemoteAddr",
			remoteAddr: "[::1]:12345",
			expected:   "::1",
		},
		{
			name:       "invalid IP in X-Forwarded-For falls back to RemoteAddr",
			xff:        "not-an-ip",
			remoteAddr: "10.0.0.1:12345",
			expected:   "10.0.0.1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remoteAddr
			if tt.xff != "" {
				req.Header.Set("X-Forwarded-For", tt.xff)
			}
			if tt.xRealIP != "" {
				req.Header.Set("X-Real-IP", tt.xRealIP)
			}

			ip := rl.extractClientIP(req)
			if ip != tt.expected {
				t.Errorf("extractClientIP() = %q, expected %q", ip, tt.expected)
			}
		})
	}
}

func TestExtractClientIP_NoTrustProxy(t *testing.T) {
	cfg := config.ResilienceConfig{
		RateLimitRPS:   1,
		RateLimitBurst: 1,
		TrustProxy:     false, // Default: don't trust proxy headers
	}
	rl := NewRateLimiterWithTTL(context.Background(), cfg, time.Hour)

	tests := []struct {
		name       string
		xff        string
		xRealIP    string
		remoteAddr string
		expected   string
	}{
		{
			name:       "ignores X-Forwarded-For when TrustProxy is false",
			xff:        "203.0.113.195",
			remoteAddr: "10.0.0.1:12345",
			expected:   "10.0.0.1",
		},
		{
			name:       "ignores X-Real-IP when TrustProxy is false",
			xRealIP:    "198.51.100.178",
			remoteAddr: "10.0.0.1:12345",
			expected:   "10.0.0.1",
		},
		{
			name:       "uses RemoteAddr directly",
			remoteAddr: "192.168.1.1:12345",
			expected:   "192.168.1.1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remoteAddr
			if tt.xff != "" {
				req.Header.Set("X-Forwarded-For", tt.xff)
			}
			if tt.xRealIP != "" {
				req.Header.Set("X-Real-IP", tt.xRealIP)
			}

			ip := rl.extractClientIP(req)
			if ip != tt.expected {
				t.Errorf("extractClientIP() = %q, expected %q", ip, tt.expected)
			}
		})
	}
}

func TestRateLimiter_XForwardedForUsedForRateLimiting(t *testing.T) {
	cfg := config.ResilienceConfig{
		RateLimitRPS:   1,
		RateLimitBurst: 1,
		TrustProxy:     true, // Enable proxy header trust for this test
	}
	rl := NewRateLimiterWithTTL(context.Background(), cfg, time.Hour)

	handler := rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Request from proxy with X-Forwarded-For
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "10.0.0.1:12345" // Proxy IP
	req1.Header.Set("X-Forwarded-For", "203.0.113.195")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req1)
	if rec.Code != http.StatusOK {
		t.Errorf("first request: got status %d, expected %d", rec.Code, http.StatusOK)
	}

	// Second request from same client (same X-Forwarded-For)
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "10.0.0.2:54321"                  // Different proxy IP
	req2.Header.Set("X-Forwarded-For", "203.0.113.195") // Same client IP

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req2)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("second request from same client: got status %d, expected %d", rec.Code, http.StatusTooManyRequests)
	}

	// Request from different client should pass
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "10.0.0.1:12345"
	req3.Header.Set("X-Forwarded-For", "198.51.100.178") // Different client IP

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req3)
	if rec.Code != http.StatusOK {
		t.Errorf("request from different client: got status %d, expected %d", rec.Code, http.StatusOK)
	}
}

func TestRateLimiter_CleanupGoroutineStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cfg := config.ResilienceConfig{RateLimitRPS: 1, RateLimitBurst: 1}

		// Use short TTL so cleanup goroutine ticks quickly
		_ = NewRateLimiterWithTTL(ctx, cfg, 50*time.Millisecond)

		// Advance time to trigger cleanup tick
		time.Sleep(100 * time.Millisecond)

		before := runtime.NumGoroutine()
		cancel()
		time.Sleep(time.Millisecond) // Allow goroutine to exit
		after := runtime.NumGoroutine()

		if after >= before {
			t.Errorf("goroutine leak: before=%d, after=%d", before, after)
		}
	})
}

func TestRateLimiter_ConcurrentAccess(t *testing.T) {
	ctx := context.Background()
	cfg := config.ResilienceConfig{RateLimitRPS: 1000, RateLimitBurst: 100}
	rl := NewRateLimiterWithTTL(ctx, cfg, time.Hour)

	handler := rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	var wg sync.WaitGroup
	for i := range 100 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 100 {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.RemoteAddr = fmt.Sprintf("192.168.1.%d:12345", id%256)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
			}
		}(i)
	}
	wg.Wait()
}

func TestRateLimiter_IgnoresXFFWhenTrustProxyFalse(t *testing.T) {
	// Same X-Forwarded-For, different RemoteAddr
	// Should use separate buckets when TrustProxy=false
	cfg := config.ResilienceConfig{
		RateLimitRPS:   1,
		RateLimitBurst: 1,
		TrustProxy:     false, // Critical: do not trust proxy headers
	}
	rl := NewRateLimiterWithTTL(context.Background(), cfg, time.Hour)

	handler := rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Attacker tries to spoof IP via X-Forwarded-For
	// All requests claim to be from 203.0.113.195, but have different RemoteAddr
	spoofedIP := "203.0.113.195"

	// Request 1 from real IP 192.168.1.1
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "192.168.1.1:12345"
	req1.Header.Set("X-Forwarded-For", spoofedIP)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req1)
	if rec.Code != http.StatusOK {
		t.Errorf("req1: got status %d, expected %d", rec.Code, http.StatusOK)
	}

	// Request 2 from same real IP - should be rate limited (uses RemoteAddr, not XFF)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req1)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("req2 same IP: got status %d, expected %d (rate limited)", rec.Code, http.StatusTooManyRequests)
	}

	// Request 3 from DIFFERENT real IP 192.168.1.2 but same spoofed XFF
	// Should succeed because TrustProxy=false means we use RemoteAddr
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "192.168.1.2:12345"
	req3.Header.Set("X-Forwarded-For", spoofedIP) // Same spoofed IP

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req3)
	if rec.Code != http.StatusOK {
		t.Errorf("req3 different RemoteAddr: got status %d, expected %d", rec.Code, http.StatusOK)
	}

	// Verify we have 2 clients tracked (by their real IPs, not the spoofed one)
	if count := rl.ClientCount(); count != 2 {
		t.Errorf("client count = %d, expected 2 (one per real IP)", count)
	}
}

func TestRateLimiter_XFFSpoofingPreventedByDefault(t *testing.T) {
	// When TrustProxy is false (default), attackers cannot bypass rate limiting
	// by sending requests with the same X-Forwarded-For from different IPs
	cfg := config.ResilienceConfig{
		RateLimitRPS:   1,
		RateLimitBurst: 2, // Allow 2 requests per IP
		TrustProxy:     false,
	}
	rl := NewRateLimiterWithTTL(context.Background(), cfg, time.Hour)

	handler := rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Attacker claims to be victim's IP in XFF header
	victimIP := "10.0.0.100"

	// Attacker sends multiple requests from different source IPs but same XFF
	// If XFF were trusted, all requests would count against victim's rate limit
	successCount := 0
	for i := range 5 {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = fmt.Sprintf("192.168.1.%d:12345", i+1) // Different real IP each time
		req.Header.Set("X-Forwarded-For", victimIP)             // All claim to be victim

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			successCount++
		}
	}

	// With TrustProxy=false, each unique RemoteAddr gets its own bucket
	// So all 5 requests should succeed (each from different real IP)
	if successCount != 5 {
		t.Errorf("success count = %d, expected 5 (XFF should be ignored)", successCount)
	}
}

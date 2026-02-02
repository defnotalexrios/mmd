package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexrios/memed/internal/app/api/config"
)

// BenchmarkExtractClientIP measures IP extraction performance.
// This is called on every request for rate limiting, so it must be fast.
//
// Run with: go test -bench=BenchmarkExtractClientIP -benchmem ./internal/app/api/middleware/...
func BenchmarkExtractClientIP(b *testing.B) {
	rl := &RateLimiter{trustProxy: false}
	rlTrusted := &RateLimiter{trustProxy: true}

	b.Run("remote_addr_only", func(b *testing.B) {
		req := httptest.NewRequest("GET", "/test", nil)
		req.RemoteAddr = "192.168.1.100:54321"

		b.ResetTimer()
		for range b.N {
			_ = rl.extractClientIP(req)
		}
	})

	b.Run("with_xff_trusted", func(b *testing.B) {
		req := httptest.NewRequest("GET", "/test", nil)
		req.RemoteAddr = "10.0.0.1:54321"
		req.Header.Set("X-Forwarded-For", "203.0.113.50, 70.41.3.18, 150.172.238.178")

		b.ResetTimer()
		for range b.N {
			_ = rlTrusted.extractClientIP(req)
		}
	})

	b.Run("with_xff_untrusted", func(b *testing.B) {
		req := httptest.NewRequest("GET", "/test", nil)
		req.RemoteAddr = "10.0.0.1:54321"
		req.Header.Set("X-Forwarded-For", "203.0.113.50, 70.41.3.18, 150.172.238.178")

		b.ResetTimer()
		for range b.N {
			_ = rl.extractClientIP(req)
		}
	})

	b.Run("ipv6_address", func(b *testing.B) {
		req := httptest.NewRequest("GET", "/test", nil)
		req.RemoteAddr = "[2001:db8::1]:54321"

		b.ResetTimer()
		for range b.N {
			_ = rl.extractClientIP(req)
		}
	})
}

// BenchmarkRateLimiterAllow measures rate limiter check performance.
// Called on every request, must be fast even under high concurrency.
func BenchmarkRateLimiterAllow(b *testing.B) {
	cfg := config.ResilienceConfig{
		RateLimitRPS:   1000,
		RateLimitBurst: 100,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rl := NewRateLimiter(ctx, cfg)

	b.Run("single_ip", func(b *testing.B) {
		limiter := rl.getLimiter("192.168.1.1")

		b.ResetTimer()
		for range b.N {
			limiter.Allow()
		}
	})

	b.Run("get_limiter_existing", func(b *testing.B) {
		// Pre-create the limiter
		_ = rl.getLimiter("192.168.1.100")

		b.ResetTimer()
		for range b.N {
			_ = rl.getLimiter("192.168.1.100")
		}
	})

	b.Run("get_limiter_new", func(b *testing.B) {
		b.ResetTimer()
		for i := range b.N {
			// Each iteration creates a new IP to test new limiter creation
			ip := "10.0.0." + string(rune('0'+i%10))
			_ = rl.getLimiter(ip)
		}
	})
}

// BenchmarkMiddlewareChain measures the overhead of the full middleware stack.
func BenchmarkMiddlewareChain(b *testing.B) {
	// Simple handler that just returns 200
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// Build middleware chain
	wrapped := SecurityHeaders(handler)
	wrapped = Recovery(wrapped)
	wrapped = RequestID(wrapped)

	req := httptest.NewRequest("GET", "/test", nil)

	b.ResetTimer()
	for range b.N {
		rec := httptest.NewRecorder()
		wrapped.ServeHTTP(rec, req)
	}
}

// BenchmarkSecurityHeaders measures security header middleware overhead.
func BenchmarkSecurityHeaders(b *testing.B) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	wrapped := SecurityHeaders(handler)
	req := httptest.NewRequest("GET", "/test", nil)

	b.ResetTimer()
	for range b.N {
		rec := httptest.NewRecorder()
		wrapped.ServeHTTP(rec, req)
	}
}

// BenchmarkRequestID measures request ID generation overhead.
func BenchmarkRequestID(b *testing.B) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	wrapped := RequestID(handler)
	req := httptest.NewRequest("GET", "/test", nil)

	b.ResetTimer()
	for range b.N {
		rec := httptest.NewRecorder()
		wrapped.ServeHTTP(rec, req)
	}
}

// BenchmarkRecovery measures panic recovery middleware overhead.
func BenchmarkRecovery(b *testing.B) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	wrapped := Recovery(handler)
	req := httptest.NewRequest("GET", "/test", nil)

	b.ResetTimer()
	for range b.N {
		rec := httptest.NewRecorder()
		wrapped.ServeHTTP(rec, req)
	}
}

// Package middleware provides HTTP middleware components for the API server.
package middleware

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/alexrios/memed/internal/app/api/config"
)

// clientLimiter holds a rate limiter and its last access time for TTL-based cleanup.
type clientLimiter struct {
	limiter    *rate.Limiter
	lastAccess atomic.Int64 // Unix nano timestamp for atomic access
}

// RateLimiter is a per-IP token bucket rate limiter middleware.
// Each client IP gets its own rate limiter to prevent one client from
// exhausting the rate limit for all users.
type RateLimiter struct {
	clients    sync.Map // map[string]*clientLimiter
	rps        rate.Limit
	burst      int
	ttl        time.Duration
	trustProxy bool
}

// defaultCleanupTTL is the duration after which idle client limiters are removed.
const defaultCleanupTTL = 10 * time.Minute

// NewRateLimiter creates a new per-IP rate limiter with the given configuration.
// Starts a background goroutine for cleanup of stale entries.
// The cleanup goroutine stops when the context is canceled.
func NewRateLimiter(ctx context.Context, cfg config.ResilienceConfig) *RateLimiter {
	rl := &RateLimiter{
		rps:        rate.Limit(cfg.RateLimitRPS),
		burst:      cfg.RateLimitBurst,
		ttl:        defaultCleanupTTL,
		trustProxy: cfg.TrustProxy,
	}

	// Start background cleanup goroutine
	go rl.cleanupLoop(ctx)

	return rl
}

// NewRateLimiterWithTTL creates a rate limiter with a custom TTL for testing.
// The cleanup goroutine stops when the context is canceled.
func NewRateLimiterWithTTL(ctx context.Context, cfg config.ResilienceConfig, ttl time.Duration) *RateLimiter {
	rl := &RateLimiter{
		rps:        rate.Limit(cfg.RateLimitRPS),
		burst:      cfg.RateLimitBurst,
		ttl:        ttl,
		trustProxy: cfg.TrustProxy,
	}

	go rl.cleanupLoop(ctx)

	return rl
}

// getLimiter returns the rate limiter for the given IP, creating one if needed.
func (rl *RateLimiter) getLimiter(ip string) *rate.Limiter {
	now := time.Now().UnixNano()

	// Try to load existing limiter
	if val, ok := rl.clients.Load(ip); ok {
		cl := val.(*clientLimiter)
		cl.lastAccess.Store(now)
		return cl.limiter
	}

	// Create new limiter for this IP
	cl := &clientLimiter{
		limiter: rate.NewLimiter(rl.rps, rl.burst),
	}
	cl.lastAccess.Store(now)

	// Store or load existing (handles race condition)
	actual, _ := rl.clients.LoadOrStore(ip, cl)
	return actual.(*clientLimiter).limiter
}

// cleanupLoop periodically removes stale client limiters to prevent memory leaks.
// Stops when the context is canceled.
func (rl *RateLimiter) cleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(rl.ttl / 2)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rl.cleanup()
		}
	}
}

// cleanup removes client limiters that have not been accessed within the TTL.
// This method is safe for concurrent use as sync.Map operations are thread-safe.
func (rl *RateLimiter) cleanup() {
	now := time.Now()
	rl.clients.Range(func(key, value any) bool {
		cl := value.(*clientLimiter)
		lastAccess := time.Unix(0, cl.lastAccess.Load())
		if now.Sub(lastAccess) > rl.ttl {
			rl.clients.Delete(key)
			slog.Debug("removed stale rate limiter", "ip", key)
		}
		return true
	})
}

// ClientCount returns the number of tracked clients. Useful for monitoring.
func (rl *RateLimiter) ClientCount() int {
	count := 0
	rl.clients.Range(func(_, _ any) bool {
		count++
		return true
	})
	return count
}

// Middleware returns an HTTP middleware that enforces per-IP rate limiting.
func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := rl.extractClientIP(r)
		limiter := rl.getLimiter(ip)

		if !limiter.Allow() {
			slog.Warn("rate limit exceeded",
				"path", r.URL.Path,
				"client_ip", ip,
				"remote_addr", r.RemoteAddr)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			if err := json.NewEncoder(w).Encode(map[string]string{
				"code":    "RATE_LIMITED",
				"message": "Too many requests. Please retry after 1 second.",
			}); err != nil {
				slog.Error("failed to encode rate limit response", "error", err)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

// extractClientIP extracts the client IP address from the request.
// When trustProxy is false (default), only uses RemoteAddr to prevent IP spoofing.
// When trustProxy is true, checks X-Forwarded-For and X-Real-IP headers first.
// Always validates IP format before returning.
func (rl *RateLimiter) extractClientIP(r *http.Request) string {
	// Only trust proxy headers when explicitly configured
	if rl.trustProxy {
		// Check X-Forwarded-For header (may contain multiple IPs)
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			// X-Forwarded-For format: "client, proxy1, proxy2"
			// Take the first (leftmost) IP which is the original client
			ips := strings.Split(xff, ",")
			if len(ips) > 0 {
				ip := strings.TrimSpace(ips[0])
				if isValidIP(ip) {
					return ip
				}
				slog.Debug("invalid IP in X-Forwarded-For header", "value", ip)
			}
		}

		// Check X-Real-IP header (single IP set by some proxies)
		if xri := r.Header.Get("X-Real-IP"); xri != "" {
			ip := strings.TrimSpace(xri)
			if isValidIP(ip) {
				return ip
			}
			slog.Debug("invalid IP in X-Real-IP header", "value", ip)
		}
	}

	// Fall back to RemoteAddr, stripping the port
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		// RemoteAddr might not have a port (e.g., Unix socket)
		return r.RemoteAddr
	}
	return ip
}

// isValidIP checks if the given string is a valid IPv4 or IPv6 address.
func isValidIP(ip string) bool {
	return net.ParseIP(ip) != nil
}

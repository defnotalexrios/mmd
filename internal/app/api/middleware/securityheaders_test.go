package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSecurityHeaders_AllHeadersSet(t *testing.T) {
	handler := SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	tests := []struct {
		header   string
		expected string
	}{
		{"X-Content-Type-Options", "nosniff"},
		{"X-Frame-Options", "DENY"},
		{"Referrer-Policy", "strict-origin-when-cross-origin"},
		{"Content-Security-Policy", "default-src 'self'"},
		{"Permissions-Policy", "accelerometer=()"},
	}

	for _, tt := range tests {
		t.Run(tt.header, func(t *testing.T) {
			got := rec.Header().Get(tt.header)
			if got == "" {
				t.Errorf("%s header is missing", tt.header)
				return
			}
			// For CSP and Permissions-Policy, check they contain expected prefix
			// For others, check exact match
			if tt.header == "Content-Security-Policy" || tt.header == "Permissions-Policy" {
				if len(got) < len(tt.expected) || got[:len(tt.expected)] != tt.expected {
					t.Errorf("%s = %q, expected to start with %q", tt.header, got, tt.expected)
				}
			} else if got != tt.expected {
				t.Errorf("%s = %q, expected %q", tt.header, got, tt.expected)
			}
		})
	}
}

func TestSecurityHeaders_PassesThroughNormalRequests(t *testing.T) {
	handler := SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("created"))
	}))

	req := httptest.NewRequest(http.MethodPost, "/resource", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Errorf("got status %d, expected %d", rec.Code, http.StatusCreated)
	}
	if rec.Body.String() != "created" {
		t.Errorf("body = %s, expected created", rec.Body.String())
	}

	// Verify security headers are still present
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("X-Content-Type-Options header missing after pass-through")
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("Content-Security-Policy header missing after pass-through")
	}
}

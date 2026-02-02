package pg

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedactCredentials(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "postgres URL with credentials",
			input:    "postgres://myuser:secretpass@localhost:5432/mydb",
			expected: "postgres://***:***@localhost:5432/mydb",
		},
		{
			name:     "postgres URL with URL-encoded special chars",
			input:    "postgres://admin:p%40ss%21w0rd@db.example.com:5432/production",
			expected: "postgres://***:***@db.example.com:5432/production",
		},
		{
			name:     "error message containing URL",
			input:    `failed to connect to "postgres://user:pass@host:5432/db": connection refused`,
			expected: `failed to connect to "postgres://***:***@host:5432/db": connection refused`,
		},
		{
			name:     "URL without credentials",
			input:    "postgres://localhost:5432/mydb",
			expected: "postgres://localhost:5432/mydb",
		},
		{
			name:     "no URL at all",
			input:    "some other error message",
			expected: "some other error message",
		},
		{
			name:     "multiple URLs in message",
			input:    "primary: postgres://u1:p1@host1/db, replica: postgres://u2:p2@host2/db",
			expected: "primary: postgres://***:***@host1/db, replica: postgres://***:***@host2/db",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RedactCredentials(tt.input)
			if result != tt.expected {
				t.Errorf("RedactCredentials(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestRedactCredentials_EdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "empty string",
			input:    "",
			expected: "",
		},
		{
			name:     "postgresql scheme with credentials",
			input:    "postgresql://user:pass@host:5432/db",
			expected: "postgresql://***:***@host:5432/db",
		},
		{
			name:     "mysql scheme with credentials",
			input:    "mysql://root:secret@localhost:3306/mydb",
			expected: "mysql://***:***@localhost:3306/mydb",
		},
		{
			name:     "redis scheme with credentials",
			input:    "redis://default:mypassword@redis.example.com:6379",
			expected: "redis://***:***@redis.example.com:6379",
		},
		{
			name:     "password with special URL-encoded characters",
			input:    "postgres://user:p%40%24%24w%3A%2Frd@host/db",
			expected: "postgres://***:***@host/db",
		},
		{
			name:     "username with special characters",
			input:    "postgres://admin%40company:pass@host/db",
			expected: "postgres://***:***@host/db",
		},
		{
			name:     "very long password",
			input:    "postgres://user:averylongpasswordthatismorethan50characterslong123456@host/db",
			expected: "postgres://***:***@host/db",
		},
		{
			name:     "password with unicode (URL-encoded)",
			input:    "postgres://user:%E2%9C%93pass@host/db",
			expected: "postgres://***:***@host/db",
		},
		{
			name:     "URL in middle of multi-line error",
			input:    "Error occurred:\nConnection to postgres://user:secret@db.example.com:5432/mydb failed\nRetrying in 5s",
			expected: "Error occurred:\nConnection to postgres://***:***@db.example.com:5432/mydb failed\nRetrying in 5s",
		},
		{
			name:     "credentials with empty password",
			input:    "postgres://user:@host/db",
			expected: "postgres://user:@host/db", // No match - password is empty
		},
		{
			name:     "IPv6 host with credentials",
			input:    "postgres://user:pass@[::1]:5432/db",
			expected: "postgres://***:***@[::1]:5432/db",
		},
		{
			name:     "URL with query parameters after credentials",
			input:    "postgres://user:pass@host:5432/db?sslmode=require&timeout=30",
			expected: "postgres://***:***@host:5432/db?sslmode=require&timeout=30",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RedactCredentials(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestNewPool_InvalidURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr string
	}{
		{
			name:    "completely invalid URL",
			url:     "not-a-valid-url",
			wantErr: "parsing database config",
		},
		{
			name:    "missing scheme",
			url:     "localhost:5432/mydb",
			wantErr: "parsing database config",
		},
		{
			name:    "invalid port",
			url:     "postgres://user:pass@localhost:not-a-port/db",
			wantErr: "parsing database config",
		},
		{
			name:    "invalid scheme",
			url:     "invalid://user:pass@localhost:5432/db",
			wantErr: "parsing database config",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
			defer cancel()

			cfg := PoolConfig{
				URL:               tt.url,
				MaxConns:          5,
				MinConns:          1,
				MaxConnLifetime:   time.Hour,
				MaxConnIdleTime:   30 * time.Minute,
				HealthCheckPeriod: 30 * time.Second,
			}

			pool, err := NewPool(ctx, cfg)

			require.Error(t, err)
			assert.Nil(t, pool)
			assert.Contains(t, err.Error(), tt.wantErr)
			// Verify error wraps ErrDatabaseOperation
			assert.True(t, errors.Is(err, ErrDatabaseOperation), "error should wrap ErrDatabaseOperation")
		})
	}
}

func TestNewPool_ConnectionFailure(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr string
	}{
		{
			name:    "unreachable host",
			url:     "postgres://user:pass@192.0.2.1:5432/db", // TEST-NET-1, guaranteed unreachable
			wantErr: "database operation failed",
		},
		{
			name:    "wrong port",
			url:     "postgres://user:pass@localhost:59999/db", // Unlikely to have anything on this port
			wantErr: "database operation failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Use a short timeout since we expect connection failure
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()

			cfg := PoolConfig{
				URL:               tt.url,
				MaxConns:          5,
				MinConns:          0, // Allow 0 min to not block on startup
				MaxConnLifetime:   time.Hour,
				MaxConnIdleTime:   30 * time.Minute,
				HealthCheckPeriod: 30 * time.Second,
			}

			pool, err := NewPool(ctx, cfg)

			require.Error(t, err)
			assert.Nil(t, pool)
			assert.Contains(t, err.Error(), tt.wantErr)
			// Verify credentials are redacted in the error message
			assert.NotContains(t, err.Error(), "pass", "password should be redacted")
			// Verify error wraps ErrDatabaseOperation
			assert.True(t, errors.Is(err, ErrDatabaseOperation), "error should wrap ErrDatabaseOperation")
		})
	}
}

func TestSanitizeDBError(t *testing.T) {
	t.Run("nil error returns nil", func(t *testing.T) {
		result := SanitizeDBError("test", nil)
		assert.Nil(t, result)
	})

	t.Run("wraps error with ErrDatabaseOperation sentinel", func(t *testing.T) {
		originalErr := errors.New("connection failed") //nolint:err113 // Test error
		result := SanitizeDBError("connecting", originalErr)

		require.Error(t, result)
		assert.True(t, errors.Is(result, ErrDatabaseOperation), "should wrap ErrDatabaseOperation")
	})

	t.Run("includes operation name in error message", func(t *testing.T) {
		originalErr := errors.New("timeout") //nolint:err113 // Test error
		result := SanitizeDBError("query_users", originalErr)

		require.Error(t, result)
		assert.Contains(t, result.Error(), "query_users")
	})

	t.Run("redacts credentials from error message", func(t *testing.T) {
		errWithCreds := errors.New(`failed to connect to "postgres://admin:supersecret@db.prod.com:5432/mydb"`) //nolint:err113 // Test error
		result := SanitizeDBError("connecting", errWithCreds)

		require.Error(t, result)
		assert.NotContains(t, result.Error(), "supersecret", "password should be redacted")
		assert.NotContains(t, result.Error(), "admin:", "username should be redacted")
		assert.Contains(t, result.Error(), "***:***@", "should contain redaction marker")
	})

	t.Run("preserves error structure for unwrapping", func(t *testing.T) {
		originalErr := errors.New("original error") //nolint:err113 // Test error
		result := SanitizeDBError("test_op", originalErr)

		require.Error(t, result)
		// Should be able to check for sentinel error
		assert.True(t, errors.Is(result, ErrDatabaseOperation))
		// Should contain operation and original message (redacted)
		assert.Contains(t, result.Error(), "test_op")
		assert.Contains(t, result.Error(), "original error")
	})

	t.Run("handles wrapped errors with credentials", func(t *testing.T) {
		innerErr := errors.New(`connection to postgres://user:mypassword@host/db refused`) //nolint:err113 // Test error
		wrappedErr := errors.New("retry failed: " + innerErr.Error())                      //nolint:err113 // Test error
		result := SanitizeDBError("operation", wrappedErr)

		require.Error(t, result)
		assert.NotContains(t, result.Error(), "mypassword")
	})
}

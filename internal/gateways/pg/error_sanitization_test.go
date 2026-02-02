package pg

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSanitizeDBError_RedactsCredentials verifies that sensitive information
// is properly removed from error messages before they are returned to callers.
func TestSanitizeDBError_RedactsCredentials(t *testing.T) {
	tests := []struct {
		name           string
		operation      string
		originalError  error
		mustNotContain []string
		mustContain    []string
	}{
		{
			name:           "password in connection string is redacted",
			operation:      "connecting",
			originalError:  errors.New(`failed to connect to "postgres://admin:supersecret@db.prod.com:5432/mydb": connection refused`), //nolint:err113 // Test error
			mustNotContain: []string{"supersecret", "admin:"},
			mustContain:    []string{"***:***@", "connecting", "db.prod.com"},
		},
		{
			name:           "multiple passwords in error are all redacted",
			operation:      "failover",
			originalError:  errors.New(`primary postgres://u1:p1@host1/db failed, replica postgres://u2:p2@host2/db failed`), //nolint:err113 // Test error
			mustNotContain: []string{"p1@", "p2@", "u1:", "u2:"},
			mustContain:    []string{"***:***@host1", "***:***@host2"},
		},
		{
			name:           "URL-encoded password is redacted",
			operation:      "parsing",
			originalError:  errors.New(`invalid connection: postgres://user:p%40ss%3Fw%3Drd@host/db`), //nolint:err113 // Test error
			mustNotContain: []string{"p%40ss%3Fw%3Drd"},
			mustContain:    []string{"***:***@host"},
		},
		{
			name:           "error without credentials passes through",
			operation:      "query",
			originalError:  errors.New("syntax error at position 42"), //nolint:err113 // Test error
			mustNotContain: []string{},
			mustContain:    []string{"syntax error at position 42"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(tt.operation, tt.originalError)

			require.Error(t, result)
			errMsg := result.Error()

			for _, forbidden := range tt.mustNotContain {
				assert.NotContains(t, errMsg, forbidden,
					"error message should not contain: %s", forbidden)
			}

			for _, required := range tt.mustContain {
				assert.Contains(t, errMsg, required,
					"error message should contain: %s", required)
			}
		})
	}
}

// TestSanitizeDBError_WrapsWithSentinel verifies that sanitized errors
// properly wrap the sentinel error for error type checking.
func TestSanitizeDBError_WrapsWithSentinel(t *testing.T) {
	tests := []struct {
		name          string
		operation     string
		originalError error
	}{
		{
			name:          "connection error wraps sentinel",
			operation:     "connecting",
			originalError: errors.New("connection refused"), //nolint:err113 // Test error
		},
		{
			name:          "query error wraps sentinel",
			operation:     "executing query",
			originalError: errors.New("timeout exceeded"), //nolint:err113 // Test error
		},
		{
			name:          "parse error wraps sentinel",
			operation:     "parsing config",
			originalError: errors.New("invalid URL format"), //nolint:err113 // Test error
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(tt.operation, tt.originalError)

			require.Error(t, result)
			assert.True(t, errors.Is(result, ErrDatabaseOperation),
				"sanitized error should wrap ErrDatabaseOperation")
		})
	}
}

// TestSanitizeDBError_PreservesContext verifies that the error retains
// useful debugging information (minus credentials).
func TestSanitizeDBError_PreservesContext(t *testing.T) {
	t.Run("preserves operation name", func(t *testing.T) {
		operations := []string{
			"connecting",
			"executing query",
			"parsing config",
			"pinging database",
			"get_user_segmentations",
		}

		for _, op := range operations {
			result := SanitizeDBError(op, errors.New("test error")) //nolint:err113 // Test error
			assert.Contains(t, result.Error(), op)
		}
	})

	t.Run("preserves error description without credentials", func(t *testing.T) {
		// Error with useful debugging info (timeout value, table name, etc.)
		originalErr := errors.New("query timeout after 30s on table segmentations") //nolint:err113 // Test error
		result := SanitizeDBError("query", originalErr)

		errMsg := result.Error()
		assert.Contains(t, errMsg, "timeout")
		assert.Contains(t, errMsg, "30s")
		assert.Contains(t, errMsg, "segmentations")
	})

	t.Run("preserves PostgreSQL error codes in message", func(t *testing.T) {
		originalErr := errors.New("ERROR: deadlock detected (SQLSTATE 40P01)") //nolint:err113 // Test error
		result := SanitizeDBError("transaction", originalErr)

		errMsg := result.Error()
		assert.Contains(t, errMsg, "deadlock detected")
		assert.Contains(t, errMsg, "40P01")
	})
}

// TestSanitizeDBError_NilHandling verifies nil error handling.
func TestSanitizeDBError_NilHandling(t *testing.T) {
	t.Run("returns nil for nil error", func(t *testing.T) {
		result := SanitizeDBError("operation", nil)
		assert.Nil(t, result)
	})
}

// TestSanitizeDBError_ErrorChaining verifies that error wrapping works correctly.
func TestSanitizeDBError_ErrorChaining(t *testing.T) {
	t.Run("can be wrapped further", func(t *testing.T) {
		inner := SanitizeDBError("query", errors.New("timeout")) //nolint:err113 // Test error
		outer := fmt.Errorf("handler error: %w", inner)

		// Should still be able to check for sentinel
		assert.True(t, errors.Is(outer, ErrDatabaseOperation))
	})

	t.Run("multiple sanitizations maintain sentinel", func(t *testing.T) {
		err1 := SanitizeDBError("op1", errors.New("error 1")) //nolint:err113 // Test error
		err2 := SanitizeDBError("op2", err1)

		assert.True(t, errors.Is(err2, ErrDatabaseOperation))
	})
}

// TestErrDatabaseOperation_Sentinel verifies the sentinel error behavior.
func TestErrDatabaseOperation_Sentinel(t *testing.T) {
	t.Run("sentinel is not nil", func(t *testing.T) {
		assert.NotNil(t, ErrDatabaseOperation)
	})

	t.Run("sentinel has expected message", func(t *testing.T) {
		assert.Equal(t, "database operation failed", ErrDatabaseOperation.Error())
	})

	t.Run("wrapped error matches sentinel via errors.Is", func(t *testing.T) {
		wrapped := fmt.Errorf("wrapper: %w", ErrDatabaseOperation)
		assert.True(t, errors.Is(wrapped, ErrDatabaseOperation))
	})

	t.Run("deeply wrapped error matches sentinel", func(t *testing.T) {
		level1 := fmt.Errorf("level1: %w", ErrDatabaseOperation)
		level2 := fmt.Errorf("level2: %w", level1)
		level3 := fmt.Errorf("level3: %w", level2)
		assert.True(t, errors.Is(level3, ErrDatabaseOperation))
	})
}

// TestRedactCredentials_Patterns verifies the regex pattern handles various URL formats.
func TestRedactCredentials_Patterns(t *testing.T) {
	t.Run("handles various URL schemes", func(t *testing.T) {
		schemes := []string{
			"postgres://user:pass@host/db",
			"postgresql://user:pass@host/db",
			"mysql://user:pass@host/db",
			"redis://user:pass@host/db",
			"mongodb://user:pass@host/db",
			"http://user:pass@host/path",
			"https://user:pass@host/path",
		}

		for _, url := range schemes {
			result := RedactCredentials(url)
			assert.NotContains(t, result, "pass",
				"password should be redacted in %s", url)
			assert.Contains(t, result, "***:***@",
				"should contain redaction marker in %s", url)
		}
	})

	t.Run("handles complex passwords", func(t *testing.T) {
		complexPasswords := []string{
			"postgres://user:p@ss!word@host/db",
			"postgres://user:pass:word@host/db",
			"postgres://user:pass/word@host/db",
			"postgres://user:p%40ss%21@host/db",
		}

		for _, url := range complexPasswords {
			result := RedactCredentials(url)
			assert.Contains(t, result, "***:***@",
				"should handle complex password in %s", url)
		}
	})

	t.Run("preserves non-credential parts of URL", func(t *testing.T) {
		input := "postgres://user:pass@host.example.com:5432/mydb?sslmode=require"
		result := RedactCredentials(input)

		assert.Contains(t, result, "host.example.com:5432")
		assert.Contains(t, result, "/mydb")
		assert.Contains(t, result, "sslmode=require")
	})

	t.Run("handles multiple URLs in message", func(t *testing.T) {
		input := "Failed: postgres://u1:p1@h1/db1 and postgres://u2:p2@h2/db2"
		result := RedactCredentials(input)

		assert.NotContains(t, result, "p1@")
		assert.NotContains(t, result, "p2@")
		assert.Equal(t, "Failed: postgres://***:***@h1/db1 and postgres://***:***@h2/db2", result)
	})
}

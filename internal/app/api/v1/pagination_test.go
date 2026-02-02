package v1

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexrios/memed/internal/app/api/config"
	"github.com/alexrios/memed/internal/domain/vos"
	"github.com/google/uuid"
)

func TestParsePagination(t *testing.T) {
	cfg := config.PaginationConfig{
		DefaultLimit: 100,
		MaxLimit:     2000,
	}

	tests := []struct {
		name        string
		queryString string
		wantLimit   int32
		wantCursor  uuid.UUID
		wantErr     error
	}{
		{
			name:        "uses default limit when not specified",
			queryString: "",
			wantLimit:   100,
			wantCursor:  uuid.Nil,
		},
		{
			name:        "parses valid limit",
			queryString: "?limit=50",
			wantLimit:   50,
			wantCursor:  uuid.Nil,
		},
		{
			name:        "parses valid cursor",
			queryString: "?cursor=01234567-89ab-cdef-0123-456789abcdef",
			wantLimit:   100,
			wantCursor:  uuid.MustParse("01234567-89ab-cdef-0123-456789abcdef"),
		},
		{
			name:        "parses both limit and cursor",
			queryString: "?limit=25&cursor=01234567-89ab-cdef-0123-456789abcdef",
			wantLimit:   25,
			wantCursor:  uuid.MustParse("01234567-89ab-cdef-0123-456789abcdef"),
		},
		{
			name:        "invalid limit - non-numeric",
			queryString: "?limit=abc",
			wantErr:     &InvalidLimitError{},
		},
		{
			name:        "invalid limit - zero",
			queryString: "?limit=0",
			wantErr:     &InvalidLimitError{},
		},
		{
			name:        "invalid limit - negative",
			queryString: "?limit=-5",
			wantErr:     &InvalidLimitError{},
		},
		{
			name:        "limit exceeds maximum",
			queryString: "?limit=3000",
			wantErr:     &LimitExceededError{},
		},
		{
			name:        "invalid cursor",
			queryString: "?cursor=not-a-uuid",
			wantErr:     &vos.InvalidCursorError{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/test"+tt.queryString, nil)

			page, err := ParsePagination(req, cfg)

			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				// Check error type matches
				switch tt.wantErr.(type) {
				case *InvalidLimitError:
					var limitErr *InvalidLimitError
					if !errors.As(err, &limitErr) {
						t.Fatalf("expected InvalidLimitError, got %T: %v", err, err)
					}
				case *LimitExceededError:
					var limitExceeded *LimitExceededError
					if !errors.As(err, &limitExceeded) {
						t.Fatalf("expected LimitExceededError, got %T: %v", err, err)
					}
				case *vos.InvalidCursorError:
					var cursorErr *vos.InvalidCursorError
					if !errors.As(err, &cursorErr) {
						t.Fatalf("expected InvalidCursorError, got %T: %v", err, err)
					}
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if page.Limit != tt.wantLimit {
				t.Errorf("limit = %d, want %d", page.Limit, tt.wantLimit)
			}

			if page.Cursor != tt.wantCursor {
				t.Errorf("cursor = %v, want %v", page.Cursor, tt.wantCursor)
			}
		})
	}
}

func TestInvalidLimitError(t *testing.T) {
	err := &InvalidLimitError{Limit: "abc", Err: ErrLimitNotPositive}

	if err.Error() != "invalid limit: abc" {
		t.Errorf("Error() = %q, want %q", err.Error(), "invalid limit: abc")
	}

	if err.Unwrap().Error() != "must be positive" {
		t.Errorf("Unwrap() = %q, want %q", err.Unwrap().Error(), "must be positive")
	}
}

func TestLimitExceededError(t *testing.T) {
	err := &LimitExceededError{Limit: 3000, MaxLimit: 2000}

	if err.Error() != "limit 3000 exceeds maximum 2000" {
		t.Errorf("Error() = %q, want %q", err.Error(), "limit 3000 exceeds maximum 2000")
	}
}

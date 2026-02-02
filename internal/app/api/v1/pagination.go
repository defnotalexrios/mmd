// Package v1 provides HTTP handlers for API version 1.
package v1

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/alexrios/memed/internal/app/api/config"
	"github.com/alexrios/memed/internal/domain/vos"
)

// ErrLimitNotPositive is returned when the limit parameter is not positive.
var ErrLimitNotPositive = errors.New("must be positive")

// InvalidLimitError indicates the limit parameter is invalid.
type InvalidLimitError struct {
	Limit string
	Err   error
}

func (e *InvalidLimitError) Error() string {
	return "invalid limit: " + e.Limit
}

func (e *InvalidLimitError) Unwrap() error {
	return e.Err
}

// LimitExceededError indicates the limit exceeds the maximum allowed.
type LimitExceededError struct {
	Limit    int64
	MaxLimit int32
}

func (e *LimitExceededError) Error() string {
	return fmt.Sprintf("limit %d exceeds maximum %d", e.Limit, e.MaxLimit)
}

// ParsePagination extracts and validates pagination parameters from HTTP request.
// Returns a Page value object with the validated cursor and limit.
//
// Limit handling:
//   - If not provided, uses cfg.DefaultLimit
//   - If invalid (non-numeric or <= 0), returns InvalidLimitError
//   - If exceeds cfg.MaxLimit, returns LimitExceededError
//
// Cursor handling delegated to vos.NewPage (returns vos.InvalidCursorError if invalid).
func ParsePagination(r *http.Request, cfg config.PaginationConfig) (vos.Page, error) {
	limit := cfg.DefaultLimit

	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		l, err := strconv.ParseInt(limitStr, 10, 32)
		if err != nil {
			return vos.Page{}, &InvalidLimitError{Limit: limitStr, Err: err}
		}
		if l <= 0 {
			return vos.Page{}, &InvalidLimitError{Limit: limitStr, Err: ErrLimitNotPositive}
		}
		if l > int64(cfg.MaxLimit) {
			return vos.Page{}, &LimitExceededError{Limit: l, MaxLimit: cfg.MaxLimit}
		}
		limit = int32(l)
	}

	return vos.NewPage(r.URL.Query().Get("cursor"), limit)
}

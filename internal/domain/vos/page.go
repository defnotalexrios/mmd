// Package vos provides value objects for the domain layer.
package vos

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// Common errors for Page validation.
var (
	// ErrInvalidLimit is returned when the limit is not positive.
	ErrInvalidLimit = errors.New("limit must be positive")
)

// Page encapsulates pagination parameters for cursor-based pagination.
// The cursor is a UUID v7 (time-ordered) that marks the last seen item.
type Page struct {
	Cursor uuid.UUID
	Limit  int32
}

// NewPage creates a Page from raw pagination parameters.
// Returns InvalidCursorError if the cursor string is invalid.
// Returns ErrInvalidLimit if the limit is not positive.
func NewPage(cursor string, limit int32) (Page, error) {
	if limit <= 0 {
		return Page{}, fmt.Errorf("%w: got %d", ErrInvalidLimit, limit)
	}

	var cursorUUID uuid.UUID
	if cursor != "" {
		parsed, err := uuid.Parse(cursor)
		if err != nil {
			return Page{}, &InvalidCursorError{Cursor: cursor, Err: err}
		}
		cursorUUID = parsed
	}
	return Page{Cursor: cursorUUID, Limit: limit}, nil
}

// IsFirstPage returns true if this is the first page (zero cursor).
func (p Page) IsFirstPage() bool {
	return p.Cursor == uuid.Nil
}

// InvalidCursorError indicates the cursor string could not be parsed.
type InvalidCursorError struct {
	Cursor string
	Err    error
}

func (e *InvalidCursorError) Error() string {
	return "invalid cursor: " + e.Cursor
}

func (e *InvalidCursorError) Unwrap() error {
	return e.Err
}

package vos_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexrios/memed/internal/domain/vos"
)

func TestNewPage_EmptyCursor(t *testing.T) {
	t.Parallel()

	page, err := vos.NewPage("", 10)

	require.NoError(t, err)
	assert.Equal(t, uuid.Nil, page.Cursor)
	assert.Equal(t, int32(10), page.Limit)
	assert.True(t, page.IsFirstPage())
}

func TestNewPage_ValidCursor(t *testing.T) {
	t.Parallel()

	cursorUUID := uuid.New()
	page, err := vos.NewPage(cursorUUID.String(), 20)

	require.NoError(t, err)
	assert.Equal(t, cursorUUID, page.Cursor)
	assert.Equal(t, int32(20), page.Limit)
	assert.False(t, page.IsFirstPage())
}

func TestNewPage_InvalidCursor(t *testing.T) {
	t.Parallel()

	page, err := vos.NewPage("not-a-valid-uuid", 10)

	require.Error(t, err)
	assert.Equal(t, vos.Page{}, page)

	var invalidCursorErr *vos.InvalidCursorError
	require.True(t, errors.As(err, &invalidCursorErr))
	assert.Equal(t, "not-a-valid-uuid", invalidCursorErr.Cursor)
}

func TestNewPage_ZeroLimit(t *testing.T) {
	t.Parallel()

	page, err := vos.NewPage("", 0)

	require.Error(t, err)
	assert.Equal(t, vos.Page{}, page)
	assert.ErrorIs(t, err, vos.ErrInvalidLimit)
}

func TestNewPage_NegativeLimit(t *testing.T) {
	t.Parallel()

	page, err := vos.NewPage("", -5)

	require.Error(t, err)
	assert.Equal(t, vos.Page{}, page)
	assert.ErrorIs(t, err, vos.ErrInvalidLimit)
}

func TestPage_IsFirstPage(t *testing.T) {
	t.Parallel()

	t.Run("nil cursor is first page", func(t *testing.T) {
		t.Parallel()
		page := vos.Page{Cursor: uuid.Nil, Limit: 10}
		assert.True(t, page.IsFirstPage())
	})

	t.Run("non-nil cursor is not first page", func(t *testing.T) {
		t.Parallel()
		page := vos.Page{Cursor: uuid.New(), Limit: 10}
		assert.False(t, page.IsFirstPage())
	})
}

func TestInvalidCursorError_Error(t *testing.T) {
	t.Parallel()

	err := &vos.InvalidCursorError{
		Cursor: "bad-cursor-value",
		Err:    errors.New("underlying parse error"), //nolint:err113 // Test error
	}

	expected := "invalid cursor: bad-cursor-value"
	assert.Equal(t, expected, err.Error())
}

func TestInvalidCursorError_Unwrap(t *testing.T) {
	t.Parallel()

	underlying := errors.New("uuid parse failed") //nolint:err113 // Test error
	err := &vos.InvalidCursorError{
		Cursor: "xyz",
		Err:    underlying,
	}

	unwrapped := err.Unwrap()
	assert.Equal(t, underlying, unwrapped)

	// Verify errors.Is works through the chain
	assert.True(t, errors.Is(err, underlying))
}

func TestInvalidCursorError_UnwrapNil(t *testing.T) {
	t.Parallel()

	err := &vos.InvalidCursorError{
		Cursor: "abc",
		Err:    nil,
	}

	assert.Nil(t, err.Unwrap())
}

// Package v1 provides HTTP handlers for API version 1.
package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/alexrios/memed/internal/domain/entities"
	"github.com/failsafe-go/failsafe-go/circuitbreaker"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/alexrios/memed/internal/app/api/config"
	"github.com/alexrios/memed/internal/app/api/version"
	"github.com/alexrios/memed/internal/domain/segmentation"
	"github.com/alexrios/memed/internal/domain/vos"
)

// ErrorResponse represents a structured JSON error response returned by the API.
// All error responses follow this format for consistency across endpoints.
//
// Example JSON:
//
//	{"code": "INVALID_USER_ID", "message": "user_id must be a positive integer"}
type ErrorResponse struct {
	Code    string `json:"code"`    // Machine-readable error code (e.g., "INVALID_USER_ID", "DATABASE_ERROR")
	Message string `json:"message"` // Human-readable error description
}

// SegmentationHandler handles HTTP requests for user segmentations.
type SegmentationHandler struct {
	uc              GetUserSegmentationsUsecase
	pagination      config.PaginationConfig
	businessMetrics *segmentation.BusinessMetrics
}

// NewSegmentationHandler creates a new handler with the given usecase and config.
func NewSegmentationHandler(uc GetUserSegmentationsUsecase, pagination config.PaginationConfig, businessMetrics *segmentation.BusinessMetrics) *SegmentationHandler {
	return &SegmentationHandler{
		uc:              uc,
		pagination:      pagination,
		businessMetrics: businessMetrics,
	}
}

// GetUserSegmentationsUsecase defines the interface for segmentation business logic.
// Both segmentation.GetUserSegmentationsUsecase and segmentation.NewGetUserSegmentationsCachedUsecase implement this.
type GetUserSegmentationsUsecase interface {
	GetUserSegmentations(ctx context.Context, input segmentation.GetUserSegmentationsInput) (segmentation.GetUserSegmentationsOutput, error)
}

// UserSegmentationsResponse represents the paginated API response for user segmentations.
// Results are grouped by segmentation type (specialties, drugs, patients) and include
// a cursor for fetching the next page when more results exist.
//
// Pagination uses cursor-based navigation with UUID v7 cursors for O(1) performance
// regardless of offset depth. Pass the next_cursor value as the cursor query parameter
// to retrieve subsequent pages.
type UserSegmentationsResponse struct {
	UserID      int32              `json:"user_id"`               // The user ID for which segmentations were queried
	Specialties []SegmentationItem `json:"specialties,omitempty"` // Medical specialty segmentations
	Drugs       []SegmentationItem `json:"drugs,omitempty"`       // Drug/medication segmentations
	Patients    []SegmentationItem `json:"patients,omitempty"`    // Patient-related segmentations
	NextCursor  string             `json:"next_cursor,omitempty"` // Cursor for the next page (empty if no more results)
}

// SegmentationItem represents a single segmentation record in the API response.
// Each item contains a UUID v7 identifier, display name, and arbitrary JSON payload.
type SegmentationItem struct {
	ID   string          `json:"id"`   // UUID v7
	Name string          `json:"name"` // Display name of the segmentation
	Data json.RawMessage `json:"data"` // Arbitrary JSON payload associated with this segmentation
}

// GetUserSegmentations handles GET /users/{user_id}/segmentations.
func (h *SegmentationHandler) GetUserSegmentations(w http.ResponseWriter, r *http.Request) {
	userIDStr := r.PathValue("user_id")
	userID, err := strconv.ParseInt(userIDStr, 10, 32)
	if err != nil {
		slog.Debug("invalid user_id", "user_id", userIDStr, "error", err)
		writeError(w, "INVALID_USER_ID", "user_id must be a positive integer", http.StatusBadRequest)
		return
	}
	if userID <= 0 {
		slog.Debug("invalid user_id", "user_id", userIDStr, "error", "must be positive")
		writeError(w, "INVALID_USER_ID", "user_id must be a positive integer", http.StatusBadRequest)
		return
	}

	// Add user_id to span for observability
	if span := trace.SpanFromContext(r.Context()); span.SpanContext().IsValid() {
		span.SetAttributes(attribute.Int("user.id", int(userID)))
	}

	// Parse pagination parameters
	page, err := ParsePagination(r, h.pagination)
	if err != nil {
		var limitErr *InvalidLimitError
		var limitExceededErr *LimitExceededError
		var cursorErr *vos.InvalidCursorError

		switch {
		case errors.As(err, &limitErr):
			slog.Debug("invalid limit", "limit", limitErr.Limit, "error", limitErr.Err)
			writeError(w, "INVALID_LIMIT", "limit must be a positive integer", http.StatusBadRequest)
		case errors.As(err, &limitExceededErr):
			slog.Debug("limit exceeded", "limit", limitExceededErr.Limit, "max", limitExceededErr.MaxLimit)
			writeError(w, "INVALID_LIMIT", fmt.Sprintf("limit must not exceed %d", h.pagination.MaxLimit), http.StatusBadRequest)
		case errors.As(err, &cursorErr):
			slog.Debug("invalid cursor", "cursor", cursorErr.Cursor, "error", cursorErr.Err)
			writeError(w, "INVALID_CURSOR", "cursor must be a valid UUID", http.StatusBadRequest)
		default:
			writeError(w, "INTERNAL_ERROR", "failed to parse pagination", http.StatusInternalServerError)
		}
		return
	}

	input := segmentation.GetUserSegmentationsInput{
		UserID: int32(userID),
		Page:   page,
	}

	output, err := h.uc.GetUserSegmentations(r.Context(), input)
	if err != nil {
		h.handleError(w, err, input)
		return
	}

	// Return 204 No Content if user has no segmentations (only on first page, not during pagination)
	if page.IsFirstPage() && len(output.Specialties) == 0 && len(output.Drugs) == 0 && len(output.Patients) == 0 {
		if h.businessMetrics != nil {
			h.businessMetrics.RecordEmptyQuery(r.Context(), int32(userID))
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	response := UserSegmentationsResponse{
		UserID:      int32(userID),
		Specialties: toItems(output.Specialties),
		Drugs:       toItems(output.Drugs),
		Patients:    toItems(output.Patients),
		NextCursor:  output.NextCursor,
	}

	// Record business metrics
	if h.businessMetrics != nil {
		h.businessMetrics.RecordSegmentations(r.Context(), int32(userID),
			len(response.Specialties),
			len(response.Drugs),
			len(response.Patients))
	}

	// Encode to buffer first to catch any encoding errors before writing headers
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(response); err != nil {
		slog.Error("failed to encode response",
			"user_id", userID,
			"error", err)
		writeError(w, "INTERNAL_ERROR", "failed to encode response", http.StatusInternalServerError)
		return
	}

	version.SetVersionedContentType(w, r.Context())
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.Error("failed to write response",
			"user_id", userID,
			"error", err)
	}
}

func (h *SegmentationHandler) handleError(w http.ResponseWriter, err error, input segmentation.GetUserSegmentationsInput) {
	// Circuit breaker open - fast fail with 503
	if errors.Is(err, circuitbreaker.ErrOpen) {
		writeError(w, "SERVICE_UNAVAILABLE", "database temporarily unavailable", http.StatusServiceUnavailable)
		return
	}

	// Timeout
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(w, "TIMEOUT", "request timed out", http.StatusGatewayTimeout)
		return
	}

	// Database or other errors
	slog.Error("database query failed",
		"user_id", input.UserID,
		"cursor", input.Page.Cursor.String(),
		"limit", input.Page.Limit,
		"error", err)
	writeError(w, "DATABASE_ERROR", "failed to retrieve segmentations", http.StatusInternalServerError)
}

func toItems(segs []entities.Segmentation) []SegmentationItem {
	if len(segs) == 0 {
		return nil
	}
	items := make([]SegmentationItem, len(segs))
	for i, s := range segs {
		items[i] = SegmentationItem{
			ID:   s.ID,
			Name: s.Name,
			Data: s.Data,
		}
	}
	return items
}

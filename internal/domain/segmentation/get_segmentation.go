// Package segmentation provides the business logic for user segmentation queries.
package segmentation

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"

	"github.com/alexrios/memed/internal/domain/entities"
	"github.com/alexrios/memed/internal/domain/vos"
)

// tracer is the package-level tracer for segmentation operations.
var tracer = otel.Tracer("github.com/alexrios/memed/internal/domain/segmentation")

// GetUserSegmentationsUsecase implements segmentation business logic.
//
// Graceful Degradation Strategy:
//
// When the database is unavailable (circuit breaker open), this usecase
// could be extended to return cached data. Recommended approach:
//
//  1. Redis/Memcached layer: Cache segmentations per user_id with TTL
//     - Cache key: segmentations:{user_id}
//     - TTL: 5-15 minutes depending on data freshness requirements
//
//  2. Stale-while-revalidate: Return cached data immediately, refresh async
//     - Improves perceived latency
//     - Risk: slightly stale data during high load
//
//  3. Cache warming: Pre-populate cache for active users
//     - Use import events to invalidate/update cache
//
// Implementation note: Cache should be added as an optional interface
// dependency to maintain testability and avoid tight coupling.
type GetUserSegmentationsUsecase struct {
	repo GetUserSegmentationsRelationalRepository
}

// NewGetUserSegmentationsUsecase creates a new GetUserSegmentationsUsecase with the given repository.
func NewGetUserSegmentationsUsecase(repo GetUserSegmentationsRelationalRepository) *GetUserSegmentationsUsecase {
	return &GetUserSegmentationsUsecase{repo: repo}
}

// GetUserSegmentationsRelationalRepository defines the interface for segmentation data access.
type GetUserSegmentationsRelationalRepository interface {
	GetUserSegmentationsPaginated(ctx context.Context, userID int32, page vos.Page) ([]entities.Segmentation, error)
}

// GetUserSegmentationsInput holds the input parameters for GetUserSegmentations.
type GetUserSegmentationsInput struct {
	UserID int32
	Page   vos.Page
}

// GetUserSegmentationsOutput holds the result of GetUserSegmentations.
type GetUserSegmentationsOutput struct {
	Specialties []entities.Segmentation
	Drugs       []entities.Segmentation
	Patients    []entities.Segmentation
	NextCursor  string
}

// GetUserSegmentations retrieves paginated segmentations for a user, grouped by type.
//
// Pagination Behavior:
// This implementation uses cursor-based pagination with UUID v7 (time-ordered).
// The cursor is determined by the last ID of the current page, which means:
//
//   - NewGetUserSegmentationsUsecase rows inserted during pagination MAY appear in subsequent pages
//   - Deleted rows MAY cause skips if they were on a previous page
//   - This design assumes an append-only workload (no deletions)
//
// For strictly consistent pagination (no duplicates/no skips), consider adding
// a stable timestamp cursor or snapshot isolation at the transaction level.
//
// Performance: O(1) page fetch time regardless of offset depth due to cursor design.
func (u *GetUserSegmentationsUsecase) GetUserSegmentations(ctx context.Context, input GetUserSegmentationsInput) (GetUserSegmentationsOutput, error) {
	ctx, span := tracer.Start(ctx, "GetUserSegmentations")
	defer span.End()

	span.SetAttributes(
		attribute.Int("user_id", int(input.UserID)),
		attribute.Int("limit", int(input.Page.Limit)),
	)

	segs, err := u.repo.GetUserSegmentationsPaginated(ctx, input.UserID, input.Page)
	if err != nil {
		return GetUserSegmentationsOutput{}, err
	}

	// Pre-allocate slices with estimated capacity
	estimatedPerCategory := int(input.Page.Limit/3) + 1
	specialties := make([]entities.Segmentation, 0, estimatedPerCategory)
	drugs := make([]entities.Segmentation, 0, estimatedPerCategory)
	patients := make([]entities.Segmentation, 0, estimatedPerCategory)

	var lastID string
	for _, seg := range segs {
		lastID = seg.ID

		switch seg.Type {
		case entities.SegTypeSpecialty:
			specialties = append(specialties, seg)
		case entities.SegTypeDrug:
			drugs = append(drugs, seg)
		case entities.SegTypePatient:
			patients = append(patients, seg)
		default:
			// Fail fast for unknown types - data integrity issue
			return GetUserSegmentationsOutput{}, fmt.Errorf("%w: %q (id=%s)", entities.ErrUnknownSegmentationType, seg.Type, seg.ID)
		}
	}

	output := GetUserSegmentationsOutput{
		Specialties: specialties,
		Drugs:       drugs,
		Patients:    patients,
	}

	// Set next_cursor if we got a full page
	if len(segs) == int(input.Page.Limit) && lastID != "" {
		output.NextCursor = lastID
	}

	return output, nil
}

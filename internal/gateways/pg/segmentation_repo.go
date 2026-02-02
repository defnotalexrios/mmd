package pg

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/alexrios/memed/internal/domain/entities"
	"github.com/alexrios/memed/internal/domain/vos"
	"github.com/alexrios/memed/internal/gateways/pg/metrics"
)

const instrumentationName = "github.com/alexrios/memed/internal/gateways/pg"

// SegmentationRepository implements segmentation.GetUserSegmentationsRelationalRepository using PostgreSQL.
type SegmentationRepository struct {
	queries   *Queries
	executor  *ResilientExecutor[[]GetUserSegmentationsPaginatedRow]
	dbMetrics *metrics.DBMetrics
}

// NewSegmentationRepository creates a new repository with resilience support.
func NewSegmentationRepository(db DBTX, resilience ResilienceConfig, dbMetrics *metrics.DBMetrics) *SegmentationRepository {
	return &SegmentationRepository{
		queries:   New(db),
		executor:  NewResilientExecutor[[]GetUserSegmentationsPaginatedRow](resilience),
		dbMetrics: dbMetrics,
	}
}

// GetUserSegmentationsPaginated retrieves paginated segmentations for a user.
// Implements segmentation.GetUserSegmentationsRelationalRepository interface.
func (r *SegmentationRepository) GetUserSegmentationsPaginated(ctx context.Context, userID int32, page vos.Page) ([]entities.Segmentation, error) {
	ctx, span := otel.Tracer(instrumentationName).Start(ctx, "db.get_user_segmentations")
	defer span.End()
	span.SetAttributes(
		attribute.Int("db.user_id", int(userID)),
		attribute.Int("db.limit", int(page.Limit)),
	)

	// Cursor is always marked Valid: true. For first page (nil cursor),
	// the zero UUID (00000000-0000-0000-0000-000000000000) is used,
	// which compares less than all other UUIDs, returning results from the start.
	params := GetUserSegmentationsPaginatedParams{
		UserID: userID,
		ID:     pgtype.UUID{Bytes: page.Cursor, Valid: true},
		Limit:  page.Limit,
	}

	start := time.Now()
	// Execute query with resilience (retry + circuit breaker).
	// Timeout is controlled by the parent context from the HTTP handler,
	// avoiding double-timeout issues where inner deadlines trigger retries.
	rows, err := r.executor.Execute(ctx, func(ctx context.Context) ([]GetUserSegmentationsPaginatedRow, error) {
		return r.queries.GetUserSegmentationsPaginated(ctx, params)
	})
	duration := time.Since(start).Seconds()

	// Record query metrics
	if r.dbMetrics != nil {
		r.dbMetrics.RecordQuery(ctx, "get_user_segmentations", duration, err == nil)
	}

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}

	// Convert pg rows to domain segmentations
	result := make([]entities.Segmentation, len(rows))
	for i, row := range rows {
		result[i] = entities.Segmentation{
			ID:   uuid.UUID(row.ID.Bytes).String(),
			Type: entities.SegmentationType(row.SegmentationType),
			Name: row.SegmentationName,
			Data: row.Data,
		}
	}

	return result, nil
}

// IsCircuitOpen returns true if the circuit breaker is open.
func (r *SegmentationRepository) IsCircuitOpen() bool {
	return r.executor.IsOpen()
}

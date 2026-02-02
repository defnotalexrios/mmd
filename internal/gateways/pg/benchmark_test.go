package pg_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexrios/memed/internal/gateways/pg"
	"github.com/alexrios/memed/internal/gateways/pg/pgtest"
)

// BenchmarkPaginationAtDepth measures query performance at various pagination depths.
// This validates the O(1) cursor pagination claim - performance should be constant
// regardless of how deep into the result set we paginate.
//
// Run with: go test -bench=BenchmarkPaginationAtDepth -benchmem ./internal/gateways/pg/...
func BenchmarkPaginationAtDepth(b *testing.B) {
	pool := pgtest.NewBenchDB(b)

	// Seed 10,000 rows for user 1
	const userID int32 = 1
	const totalRows = 10000
	seeded := pgtest.MustSeedSegmentationsB(b, pool, totalRows, userID)

	queries := pgtest.NewQueries(pool)
	ctx := context.Background()

	// Get cursors at various depths for benchmarking
	depths := []int{0, 100, 1000, 5000, 9000}
	cursors := make(map[int]pgtype.UUID)

	for _, depth := range depths {
		if depth == 0 {
			cursors[depth] = pgtest.NilUUID()
		} else if depth < len(seeded) {
			cursors[depth] = pgtest.ToPgtypeUUID(seeded[depth-1].ID)
		}
	}

	for _, depth := range depths {
		b.Run(fmt.Sprintf("depth_%d", depth), func(b *testing.B) {
			cursor := cursors[depth]
			params := pgtest.NewPaginatedParams(userID, cursor, 100)

			b.ResetTimer()
			for range b.N {
				_, err := queries.GetUserSegmentationsPaginated(ctx, params)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkPaginationLimit measures how different page sizes affect performance.
func BenchmarkPaginationLimit(b *testing.B) {
	pool := pgtest.NewBenchDB(b)

	const userID int32 = 1
	pgtest.MustSeedSegmentationsB(b, pool, 5000, userID)

	queries := pgtest.NewQueries(pool)
	ctx := context.Background()
	cursor := pgtest.NilUUID()

	limits := []int32{10, 50, 100, 500, 1000}

	for _, limit := range limits {
		b.Run(fmt.Sprintf("limit_%d", limit), func(b *testing.B) {
			params := pgtest.NewPaginatedParams(userID, cursor, limit)

			b.ResetTimer()
			for range b.N {
				_, err := queries.GetUserSegmentationsPaginated(ctx, params)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkUUIDConversion measures the overhead of UUID type conversions.
func BenchmarkUUIDConversion(b *testing.B) {
	id, _ := uuid.NewV7()

	b.Run("uuid_to_pgtype", func(b *testing.B) {
		for range b.N {
			_ = pgtype.UUID{Bytes: id, Valid: true}
		}
	})

	b.Run("pgtype_to_uuid", func(b *testing.B) {
		pgID := pgtype.UUID{Bytes: id, Valid: true}
		for range b.N {
			_ = uuid.UUID(pgID.Bytes)
		}
	})
}

// BenchmarkRowConversion measures the overhead of converting database rows to domain objects.
func BenchmarkRowConversion(b *testing.B) {
	// Simulate a typical query result
	rows := make([]pg.GetUserSegmentationsPaginatedRow, 100)
	for i := range rows {
		id, _ := uuid.NewV7()
		rows[i] = pg.GetUserSegmentationsPaginatedRow{
			ID:               pgtype.UUID{Bytes: id, Valid: true},
			SegmentationType: "specialty",
			SegmentationName: fmt.Sprintf("name_%d", i),
			Data:             []byte(`{"key":"value"}`),
		}
	}

	b.ResetTimer()
	for range b.N {
		result := make([]struct {
			ID               uuid.UUID
			SegmentationType string
			SegmentationName string
			Data             []byte
		}, len(rows))
		for j, row := range rows {
			result[j].ID = uuid.UUID(row.ID.Bytes)
			result[j].SegmentationType = row.SegmentationType
			result[j].SegmentationName = row.SegmentationName
			result[j].Data = row.Data
		}
	}
}

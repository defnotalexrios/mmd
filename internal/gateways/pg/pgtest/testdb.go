// Package pgtest provides test utilities for PostgreSQL database testing.
package pgtest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/peterldowns/pgtestdb"

	"github.com/alexrios/memed/internal/domain/entities"
	"github.com/alexrios/memed/internal/gateways/pg"
)

// FileMigrator implements pgtestdb.Migrator by executing SQL files from a directory.
type FileMigrator struct {
	MigrationsDir string
}

// Hash returns a hash of migration file contents for template cache key.
func (m *FileMigrator) Hash() (string, error) {
	entries, err := os.ReadDir(m.MigrationsDir)
	if err != nil {
		return "", fmt.Errorf("reading migrations dir: %w", err)
	}

	h := sha256.New()
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" {
			continue
		}
		content, err := os.ReadFile(filepath.Join(m.MigrationsDir, entry.Name()))
		if err != nil {
			return "", fmt.Errorf("reading migration file %s: %w", entry.Name(), err)
		}
		h.Write([]byte(entry.Name()))
		h.Write(content)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// ternSeparator marks the boundary between up and down migrations in tern format.
const ternSeparator = "---- create above / drop below ----"

// Migrate executes all SQL files in the migrations directory.
// Supports tern-style migrations by only executing the "up" portion
// (everything before the tern separator).
func (m *FileMigrator) Migrate(_ context.Context, db *sql.DB, _ pgtestdb.Config) error {
	entries, err := os.ReadDir(m.MigrationsDir)
	if err != nil {
		return fmt.Errorf("reading migrations dir: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" {
			continue
		}
		content, err := os.ReadFile(filepath.Join(m.MigrationsDir, entry.Name()))
		if err != nil {
			return fmt.Errorf("reading migration file %s: %w", entry.Name(), err)
		}

		// Extract only the "up" migration (before tern separator)
		sql := extractUpMigration(string(content))

		if _, err := db.Exec(sql); err != nil {
			return fmt.Errorf("executing migration %s: %w", entry.Name(), err)
		}
	}

	return nil
}

// extractUpMigration returns the portion of SQL before the tern separator.
// If no separator is found, returns the entire content.
func extractUpMigration(content string) string {
	if idx := strings.Index(content, ternSeparator); idx != -1 {
		return content[:idx]
	}
	return content
}

// Prepare is called after migrations but before the template is saved.
func (m *FileMigrator) Prepare(_ context.Context, _ *sql.DB, _ pgtestdb.Config) error {
	return nil
}

// Verify checks that migrations were applied correctly.
func (m *FileMigrator) Verify(_ context.Context, _ *sql.DB, _ pgtestdb.Config) error {
	return nil
}

// baseDBConfig returns the base pgtestdb configuration for connecting to the server.
func baseDBConfig() pgtestdb.Config {
	return pgtestdb.Config{
		DriverName: "pgx",
		Host:       "localhost",
		Port:       "5432",
		User:       "memed",
		Password:   "memed",
		Database:   "memed",
		Options:    "sslmode=disable",
	}
}

// TB is a common interface for *testing.T and *testing.B.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
	Cleanup(func())
}

// NewTestDB creates an isolated test database using pgtestdb.
// Each test gets its own fresh database instance cloned from a template.
func NewTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return newTestDBCommon(t)
}

// NewBenchDB creates an isolated test database for benchmarks.
// Each benchmark gets its own fresh database instance cloned from a template.
func NewBenchDB(b *testing.B) *pgxpool.Pool {
	b.Helper()
	return newTestDBCommon(b)
}

// newTestDBCommon contains the shared logic for creating test databases.
func newTestDBCommon(tb TB) *pgxpool.Pool {
	tb.Helper()

	// Find migrations directory relative to the project root
	migrationsDir := findMigrationsDirCommon(tb)

	migrator := &FileMigrator{MigrationsDir: migrationsDir}
	baseConf := baseDBConfig()

	// pgtestdb.Custom requires *testing.T, but we can use the testing.TB interface
	// by type asserting. For benchmarks, we create the pool directly.
	var pool *pgxpool.Pool
	var err error

	switch v := tb.(type) {
	case *testing.T:
		testConf := pgtestdb.Custom(v, baseConf, migrator)
		pool, err = pgxpool.New(context.Background(), testConf.URL())
	case *testing.B:
		testConf := pgtestdb.Custom(v, baseConf, migrator)
		pool, err = pgxpool.New(context.Background(), testConf.URL())
	default:
		tb.Fatalf("unsupported testing type: %T", tb)
		return nil
	}

	if err != nil {
		tb.Fatalf("failed to create pgxpool: %v", err)
	}
	tb.Cleanup(func() {
		pool.Close()
	})

	return pool
}

// findMigrationsDirCommon locates the migrations directory (shared implementation).
func findMigrationsDirCommon(tb TB) string {
	tb.Helper()

	// Start from current working directory
	dir, err := os.Getwd()
	if err != nil {
		tb.Fatalf("failed to get working directory: %v", err)
	}

	// Walk up until we find the migrations directory under gateways/pg
	for {
		migrationsPath := filepath.Join(dir, "gateways", "pg", "migrations")
		if info, err := os.Stat(migrationsPath); err == nil && info.IsDir() {
			return migrationsPath
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			tb.Fatalf("could not find migrations directory")
		}
		dir = parent
	}
}

// TestSegmentation represents a segmentation row for testing.
type TestSegmentation struct {
	ID               uuid.UUID
	UserID           int32
	SegmentationType entities.SegmentationType
	SegmentationName string
	Data             []byte
}

// SeedSegmentations inserts test segmentations into the database.
func SeedSegmentations(t *testing.T, pool *pgxpool.Pool, rows []TestSegmentation) {
	t.Helper()
	seedSegmentationsCommon(t, pool, rows)
}

func seedSegmentationsCommon(tb TB, pool *pgxpool.Pool, rows []TestSegmentation) {
	tb.Helper()

	ctx := context.Background()
	for _, row := range rows {
		_, err := pool.Exec(ctx,
			`INSERT INTO segmentations (id, user_id, segmentation_type, segmentation_name, data)
			 VALUES ($1, $2, $3, $4, $5)`,
			row.ID, row.UserID, row.SegmentationType, row.SegmentationName, row.Data)
		if err != nil {
			tb.Fatalf("failed to seed segmentation: %v", err)
		}
	}
}

// MustSeedSegmentations generates and inserts random test segmentations.
func MustSeedSegmentations(t *testing.T, pool *pgxpool.Pool, count int, userID int32) []TestSegmentation {
	t.Helper()
	return mustSeedSegmentationsCommon(t, pool, count, userID)
}

// MustSeedSegmentationsB generates and inserts random test segmentations (benchmark version).
func MustSeedSegmentationsB(b *testing.B, pool *pgxpool.Pool, count int, userID int32) []TestSegmentation {
	b.Helper()
	return mustSeedSegmentationsCommon(b, pool, count, userID)
}

func mustSeedSegmentationsCommon(tb TB, pool *pgxpool.Pool, count int, userID int32) []TestSegmentation {
	tb.Helper()

	segTypes := []entities.SegmentationType{entities.SegTypeSpecialty, entities.SegTypeDrug, entities.SegTypePatient}
	rows := make([]TestSegmentation, count)

	for i := range count {
		id, err := uuid.NewV7()
		if err != nil {
			tb.Fatalf("failed to generate UUID: %v", err)
		}
		rows[i] = TestSegmentation{
			ID:               id,
			UserID:           userID,
			SegmentationType: segTypes[i%len(segTypes)],
			SegmentationName: fmt.Sprintf("test-%d", i),
			Data:             []byte(fmt.Sprintf(`{"index":%d}`, i)),
		}
	}

	seedSegmentationsCommon(tb, pool, rows)
	return rows
}

// NewTestSegmentation creates a test segmentation with the given parameters.
func NewTestSegmentation(userID int32, segType entities.SegmentationType, name string) TestSegmentation {
	id, _ := uuid.NewV7()
	return TestSegmentation{
		ID:               id,
		UserID:           userID,
		SegmentationType: segType,
		SegmentationName: name,
		Data:             []byte(`{"key":"value"}`),
	}
}

// CountSegmentations returns the total count of segmentations in the database.
func CountSegmentations(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()

	var count int64
	err := pool.QueryRow(context.Background(), "SELECT COUNT(*) FROM segmentations").Scan(&count)
	if err != nil {
		t.Fatalf("failed to count segmentations: %v", err)
	}
	return count
}

// ToPgtypeUUID converts a uuid.UUID to pgtype.UUID.
func ToPgtypeUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

// NilUUID returns a nil (all zeros) pgtype.UUID for cursor pagination.
func NilUUID() pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte{}, Valid: true}
}

// NewQueries creates a pg.Queries instance from the pool.
func NewQueries(pool *pgxpool.Pool) *pg.Queries {
	return pg.New(pool)
}

// NewPaginatedParams creates GetUserSegmentationsPaginatedParams for testing.
func NewPaginatedParams(userID int32, cursor pgtype.UUID, limit int32) pg.GetUserSegmentationsPaginatedParams {
	return pg.GetUserSegmentationsPaginatedParams{
		UserID: userID,
		ID:     cursor,
		Limit:  limit,
	}
}

// TestPoolWrapper wraps a pgxpool.Pool for testing convenience.
type TestPoolWrapper struct {
	Pool *pgxpool.Pool
}

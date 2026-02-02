package v1_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexrios/memed/internal/app/api/config"
	"github.com/alexrios/memed/internal/app/api/middleware"
	v1 "github.com/alexrios/memed/internal/app/api/v1"
	"github.com/alexrios/memed/internal/domain/entities"
	"github.com/alexrios/memed/internal/domain/segmentation"
	"github.com/alexrios/memed/internal/gateways/pg"
	"github.com/alexrios/memed/internal/gateways/pg/pgtest"
)

func defaultPaginationConfig() config.PaginationConfig {
	return config.PaginationConfig{
		DefaultLimit: 100,
		MaxLimit:     2000,
	}
}

func defaultResilienceConfig() pg.ResilienceConfig {
	return pg.ResilienceConfig{
		QueryTimeout:     5 * time.Second,
		MaxRetries:       1,
		RetryBackoff:     10 * time.Millisecond,
		CircuitThreshold: 5,
		CircuitTimeout:   1 * time.Second,
	}
}

func setupTestServer(t *testing.T) (*httptest.Server, *pgtest.TestPoolWrapper) {
	t.Helper()

	pool := pgtest.NewTestDB(t)
	wrapper := &pgtest.TestPoolWrapper{Pool: pool}

	repo := pg.NewSegmentationRepository(pool, defaultResilienceConfig(), nil)
	usecase := segmentation.NewGetUserSegmentationsUsecase(repo)
	h := v1.NewSegmentationHandler(usecase, defaultPaginationConfig(), nil)

	apiMux := http.NewServeMux()
	v1.RegisterRoutes(apiMux, h)

	// Wrap with versioning middleware
	server := httptest.NewServer(middleware.Versioning(apiMux))
	t.Cleanup(func() {
		server.Close()
	})

	return server, wrapper
}

func TestGetUserSegmentations_Success(t *testing.T) {
	t.Parallel()

	t.Run("returns 200 with correct JSON structure", func(t *testing.T) {
		t.Parallel()
		server, wrapper := setupTestServer(t)

		pgtest.SeedSegmentations(t, wrapper.Pool, []pgtest.TestSegmentation{
			pgtest.NewTestSegmentation(1, entities.SegTypeSpecialty, "cardio"),
			pgtest.NewTestSegmentation(1, entities.SegTypeDrug, "aspirin"),
			pgtest.NewTestSegmentation(1, entities.SegTypePatient, "john"),
		})

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "application/vnd.memed.v1+json", resp.Header.Get("Content-Type"))

		var result v1.UserSegmentationsResponse
		err = json.NewDecoder(resp.Body).Decode(&result)
		require.NoError(t, err)

		assert.Equal(t, int32(1), result.UserID)
		assert.Len(t, result.Specialties, 1)
		assert.Len(t, result.Drugs, 1)
		assert.Len(t, result.Patients, 1)
		assert.Equal(t, "cardio", result.Specialties[0].Name)
		assert.Equal(t, "aspirin", result.Drugs[0].Name)
		assert.Equal(t, "john", result.Patients[0].Name)
	})

	t.Run("includes cache control header", func(t *testing.T) {
		t.Parallel()
		server, wrapper := setupTestServer(t)

		pgtest.SeedSegmentations(t, wrapper.Pool, []pgtest.TestSegmentation{
			pgtest.NewTestSegmentation(1, entities.SegTypeSpecialty, "cardio"),
		})

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "private, max-age=300", resp.Header.Get("Cache-Control"))
	})
}

func TestGetUserSegmentations_InvalidUserID(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		userID string
	}{
		{"non-integer", "abc"},
		{"float", "1.5"},
		{"negative overflow", "-9999999999999999999"},
		{"negative", "-1"},
		{"zero", "0"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server, _ := setupTestServer(t)

			resp, err := http.Get(fmt.Sprintf("%s/users/%s/segmentations", server.URL, tc.userID))
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()

			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

			var errResp v1.ErrorResponse
			err = json.NewDecoder(resp.Body).Decode(&errResp)
			require.NoError(t, err)
			assert.Equal(t, "INVALID_USER_ID", errResp.Code)
			assert.Equal(t, "user_id must be a positive integer", errResp.Message)
		})
	}
}

func TestGetUserSegmentations_Pagination(t *testing.T) {
	t.Parallel()

	t.Run("returns next_cursor when more pages exist", func(t *testing.T) {
		t.Parallel()
		server, wrapper := setupTestServer(t)

		pgtest.MustSeedSegmentations(t, wrapper.Pool, 15, 1)

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations?limit=10", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		var result v1.UserSegmentationsResponse
		err = json.NewDecoder(resp.Body).Decode(&result)
		require.NoError(t, err)

		assert.NotEmpty(t, result.NextCursor, "should have next_cursor when more items exist")
	})

	t.Run("no next_cursor on last page", func(t *testing.T) {
		t.Parallel()
		server, wrapper := setupTestServer(t)

		pgtest.MustSeedSegmentations(t, wrapper.Pool, 5, 1)

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations?limit=10", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		var result v1.UserSegmentationsResponse
		err = json.NewDecoder(resp.Body).Decode(&result)
		require.NoError(t, err)

		assert.Empty(t, result.NextCursor, "should not have next_cursor on last page")
	})

	t.Run("cursor navigates through pages", func(t *testing.T) {
		t.Parallel()
		server, wrapper := setupTestServer(t)

		pgtest.MustSeedSegmentations(t, wrapper.Pool, 25, 1)

		// Get first page
		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations?limit=10", server.URL))
		require.NoError(t, err)

		var page1 v1.UserSegmentationsResponse
		err = json.NewDecoder(resp.Body).Decode(&page1)
		_ = resp.Body.Close()
		require.NoError(t, err)
		require.NotEmpty(t, page1.NextCursor)

		// Get second page
		resp, err = http.Get(fmt.Sprintf("%s/users/1/segmentations?limit=10&cursor=%s", server.URL, page1.NextCursor))
		require.NoError(t, err)

		var page2 v1.UserSegmentationsResponse
		err = json.NewDecoder(resp.Body).Decode(&page2)
		_ = resp.Body.Close()
		require.NoError(t, err)
		require.NotEmpty(t, page2.NextCursor)

		// Get third page (should be last)
		resp, err = http.Get(fmt.Sprintf("%s/users/1/segmentations?limit=10&cursor=%s", server.URL, page2.NextCursor))
		require.NoError(t, err)

		var page3 v1.UserSegmentationsResponse
		err = json.NewDecoder(resp.Body).Decode(&page3)
		_ = resp.Body.Close()
		require.NoError(t, err)

		assert.Empty(t, page3.NextCursor, "third page should be last")

		// Verify total count across pages
		totalItems := countItems(page1) + countItems(page2) + countItems(page3)
		assert.Equal(t, 25, totalItems)
	})

	t.Run("invalid cursor returns 400", func(t *testing.T) {
		t.Parallel()
		server, _ := setupTestServer(t)

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations?cursor=not-a-uuid", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errResp v1.ErrorResponse
		err = json.NewDecoder(resp.Body).Decode(&errResp)
		require.NoError(t, err)
		assert.Equal(t, "INVALID_CURSOR", errResp.Code)
	})
}

func TestGetUserSegmentations_LimitValidation(t *testing.T) {
	t.Parallel()

	t.Run("uses default limit when not specified", func(t *testing.T) {
		t.Parallel()

		pool := pgtest.NewTestDB(t)
		pagination := config.PaginationConfig{
			DefaultLimit: 5,
			MaxLimit:     100,
		}

		repo := pg.NewSegmentationRepository(pool, defaultResilienceConfig(), nil)
		usecase := segmentation.NewGetUserSegmentationsUsecase(repo)
		h := v1.NewSegmentationHandler(usecase, pagination, nil)

		apiMux := http.NewServeMux()
		v1.RegisterRoutes(apiMux, h)
		server := httptest.NewServer(middleware.Versioning(apiMux))
		t.Cleanup(server.Close)

		pgtest.MustSeedSegmentations(t, pool, 20, 1)

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		var result v1.UserSegmentationsResponse
		err = json.NewDecoder(resp.Body).Decode(&result)
		require.NoError(t, err)

		// Should use default limit of 5
		totalItems := countItems(result)
		assert.Equal(t, 5, totalItems)
	})
}

func TestGetUserSegmentations_InvalidLimit(t *testing.T) {
	t.Parallel()

	t.Run("returns 400 for negative limit", func(t *testing.T) {
		t.Parallel()
		server, _ := setupTestServer(t)

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations?limit=-5", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errResp v1.ErrorResponse
		err = json.NewDecoder(resp.Body).Decode(&errResp)
		require.NoError(t, err)
		assert.Equal(t, "INVALID_LIMIT", errResp.Code)
		assert.Equal(t, "limit must be a positive integer", errResp.Message)
	})

	t.Run("returns 400 for zero limit", func(t *testing.T) {
		t.Parallel()
		server, _ := setupTestServer(t)

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations?limit=0", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errResp v1.ErrorResponse
		err = json.NewDecoder(resp.Body).Decode(&errResp)
		require.NoError(t, err)
		assert.Equal(t, "INVALID_LIMIT", errResp.Code)
		assert.Equal(t, "limit must be a positive integer", errResp.Message)
	})

	t.Run("returns 400 for non-numeric limit", func(t *testing.T) {
		t.Parallel()
		server, _ := setupTestServer(t)

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations?limit=abc", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errResp v1.ErrorResponse
		err = json.NewDecoder(resp.Body).Decode(&errResp)
		require.NoError(t, err)
		assert.Equal(t, "INVALID_LIMIT", errResp.Code)
		assert.Equal(t, "limit must be a positive integer", errResp.Message)
	})

	t.Run("returns 400 for limit exceeding max", func(t *testing.T) {
		t.Parallel()

		pool := pgtest.NewTestDB(t)
		pagination := config.PaginationConfig{
			DefaultLimit: 10,
			MaxLimit:     20,
		}

		repo := pg.NewSegmentationRepository(pool, defaultResilienceConfig(), nil)
		usecase := segmentation.NewGetUserSegmentationsUsecase(repo)
		h := v1.NewSegmentationHandler(usecase, pagination, nil)

		apiMux := http.NewServeMux()
		v1.RegisterRoutes(apiMux, h)
		server := httptest.NewServer(middleware.Versioning(apiMux))
		t.Cleanup(server.Close)

		resp, err := http.Get(fmt.Sprintf("%s/users/1/segmentations?limit=100", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		var errResp v1.ErrorResponse
		err = json.NewDecoder(resp.Body).Decode(&errResp)
		require.NoError(t, err)
		assert.Equal(t, "INVALID_LIMIT", errResp.Code)
		assert.Equal(t, "limit must not exceed 20", errResp.Message)
	})
}

func TestGetUserSegmentations_EmptyUser(t *testing.T) {
	t.Parallel()

	t.Run("returns 204 No Content", func(t *testing.T) {
		t.Parallel()
		server, _ := setupTestServer(t)

		resp, err := http.Get(fmt.Sprintf("%s/users/99999/segmentations", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	})

	t.Run("returns 204 when other users have data", func(t *testing.T) {
		t.Parallel()
		server, wrapper := setupTestServer(t)

		pgtest.MustSeedSegmentations(t, wrapper.Pool, 10, 1)

		resp, err := http.Get(fmt.Sprintf("%s/users/2/segmentations", server.URL))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	})
}

func countItems(resp v1.UserSegmentationsResponse) int {
	return len(resp.Specialties) + len(resp.Drugs) + len(resp.Patients)
}

package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/alexrios/memed/internal/app/api/middleware"
	"github.com/alexrios/memed/internal/app/api/version"
)

func TestAPIVersioning(t *testing.T) {
	t.Parallel()

	// Create a handler that echoes the version from context
	echoHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version.SetVersionedContentType(w, r.Context())
		w.WriteHeader(http.StatusOK)
	})

	t.Run("explicit v1 header returns v1 content type", func(t *testing.T) {
		t.Parallel()

		handler := middleware.Versioning(echoHandler)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept", "application/vnd.memed.v1+json")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/vnd.memed.v1+json", rec.Header().Get("Content-Type"))
	})

	t.Run("no Accept header defaults to v1", func(t *testing.T) {
		t.Parallel()

		handler := middleware.Versioning(echoHandler)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/vnd.memed.v1+json", rec.Header().Get("Content-Type"))
	})

	t.Run("application/json defaults to v1", func(t *testing.T) {
		t.Parallel()

		handler := middleware.Versioning(echoHandler)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/vnd.memed.v1+json", rec.Header().Get("Content-Type"))
	})

	t.Run("wildcard Accept defaults to v1", func(t *testing.T) {
		t.Parallel()

		handler := middleware.Versioning(echoHandler)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept", "*/*")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/vnd.memed.v1+json", rec.Header().Get("Content-Type"))
	})

	t.Run("unsupported version returns 406", func(t *testing.T) {
		t.Parallel()

		handler := middleware.Versioning(echoHandler)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept", "application/vnd.memed.v99+json")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusNotAcceptable, rec.Code)
		assert.Contains(t, rec.Body.String(), "UNSUPPORTED_API_VERSION")
	})

	t.Run("v0 returns 406", func(t *testing.T) {
		t.Parallel()

		handler := middleware.Versioning(echoHandler)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept", "application/vnd.memed.v0+json")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusNotAcceptable, rec.Code)
	})

	t.Run("malformed vendor media type defaults to v1", func(t *testing.T) {
		t.Parallel()

		handler := middleware.Versioning(echoHandler)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept", "application/vnd.memed.vX+json")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		// Malformed version treated as non-vendor media type, defaults to v1
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/vnd.memed.v1+json", rec.Header().Get("Content-Type"))
	})
}

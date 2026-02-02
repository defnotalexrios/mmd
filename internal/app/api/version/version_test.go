package version_test

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/alexrios/memed/internal/app/api/version"
)

func TestVersionFromContext(t *testing.T) {
	t.Parallel()

	t.Run("returns V1 when no version in context", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest("GET", "/test", nil)
		v := version.FromContext(req.Context())

		assert.Equal(t, version.V1, v)
	})

	t.Run("returns version when set in context", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest("GET", "/test", nil)
		ctx := version.ContextWithVersion(req.Context(), version.V1)
		v := version.FromContext(ctx)

		assert.Equal(t, version.V1, v)
	})
}

func TestAPIVersion_VendorMediaType(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "application/vnd.memed.v1+json", version.V1.VendorMediaType())
}

func TestParseAcceptHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		accept  string
		wantVer version.APIVersion
		wantOK  bool
	}{
		{"v1", "application/vnd.memed.v1+json", version.V1, true},
		{"no match", "application/json", 0, false},
		{"wildcard", "*/*", 0, false},
		{"malformed", "application/vnd.memed.vX+json", 0, false},
		{"empty", "", 0, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v, ok := version.ParseAcceptHeader(tt.accept)
			assert.Equal(t, tt.wantOK, ok)
			if ok {
				assert.Equal(t, tt.wantVer, v)
			}
		})
	}
}

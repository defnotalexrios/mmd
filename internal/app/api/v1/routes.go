package v1

import "net/http"

// RegisterRoutes registers all v1 API routes on the given mux.
func RegisterRoutes(mux *http.ServeMux, h *SegmentationHandler) {
	mux.HandleFunc("GET /users/{user_id}/segmentations", h.GetUserSegmentations)
}

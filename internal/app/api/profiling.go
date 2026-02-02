package api

import (
	"log/slog"
	"net/http"
	"net/http/pprof"
	"strings"
)

// ProfilingConfig holds configuration for pprof endpoints.
type ProfilingConfig struct {
	Enabled    bool
	PathPrefix string
}

// RegisterProfilingRoutes registers pprof debugging endpoints.
// These endpoints provide runtime profiling data for performance analysis.
//
// Available endpoints (when enabled):
//   - /debug/pprof/           - Index page with all profiles
//   - /debug/pprof/cmdline    - Command line arguments
//   - /debug/pprof/profile    - CPU profile (30 seconds by default)
//   - /debug/pprof/symbol     - Symbol lookup
//   - /debug/pprof/trace      - Execution trace (1 second by default)
//   - /debug/pprof/allocs     - Allocation profile
//   - /debug/pprof/block      - Blocking profile
//   - /debug/pprof/goroutine  - Goroutine profile
//   - /debug/pprof/heap       - Heap profile
//   - /debug/pprof/mutex      - Mutex profile
//   - /debug/pprof/threadcreate - Thread creation profile
//
// Security: These endpoints should NOT be exposed to the public internet.
// Use one of these approaches:
//  1. Bind to localhost only (e.g., separate admin server on :8081)
//  2. Require authentication via middleware
//  3. Block at load balancer/reverse proxy level
func RegisterProfilingRoutes(mux *http.ServeMux, cfg ProfilingConfig) {
	if !cfg.Enabled {
		slog.Info("pprof endpoints disabled")
		return
	}

	prefix := cfg.PathPrefix
	if prefix == "" {
		prefix = "/debug/pprof/"
	}

	// Ensure prefix ends with /
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}

	slog.Info("registering pprof endpoints", "prefix", prefix)

	// Main index
	mux.HandleFunc(prefix, pprof.Index)

	// Individual profiles
	mux.HandleFunc(prefix+"cmdline", pprof.Cmdline)
	mux.HandleFunc(prefix+"profile", pprof.Profile)
	mux.HandleFunc(prefix+"symbol", pprof.Symbol)
	mux.HandleFunc(prefix+"trace", pprof.Trace)

	// Specific profiles via the index handler with ?debug=1
	mux.Handle(prefix+"allocs", pprof.Handler("allocs"))
	mux.Handle(prefix+"block", pprof.Handler("block"))
	mux.Handle(prefix+"goroutine", pprof.Handler("goroutine"))
	mux.Handle(prefix+"heap", pprof.Handler("heap"))
	mux.Handle(prefix+"mutex", pprof.Handler("mutex"))
	mux.Handle(prefix+"threadcreate", pprof.Handler("threadcreate"))
}

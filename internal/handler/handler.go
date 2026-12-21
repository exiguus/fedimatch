// Package handler provides the HTTP handlers for the fedimatch service.
package handler

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/exiguus/fedimatch/internal/api"
	"github.com/exiguus/fedimatch/internal/ratelimit"
)

// ServiceName is reported by the /api/v1/status endpoint.
const ServiceName = "fedimatch"

// Register registers the HTTP handlers on the provided mux using the given
// optional rate limiter and optional list of trusted proxies.
// Passing a nil limiter disables rate limiting. Passing nil for trustedProxies
// means header-based client extraction is disabled and req.RemoteAddr will be
// used for rate limiting.
func Register(
	mux *http.ServeMux,
	limiter *ratelimit.Manager,
	trustedProxies []*net.IPNet,
	logger *slog.Logger,
) {
	// Healthcheck endpoints for readiness/liveness probes.
	mux.HandleFunc("/healthz", makeHealthHandler(logger))
	mux.HandleFunc("/health", makeHealthHandler(logger))
	// Status endpoint, rate limited like future public API endpoints.
	mux.HandleFunc("/api/v1/status", makeStatusHandler(limiter, trustedProxies, logger))
}

// handleRateLimit checks the request against the rate limiter and writes a
// 429 response when the limit is exceeded. It returns false in that case.
func handleRateLimit(
	writer http.ResponseWriter,
	req *http.Request,
	limiter *ratelimit.Manager,
	trusted []*net.IPNet,
) bool {
	if limiter == nil {
		return true
	}
	clientIP := req.RemoteAddr
	if len(trusted) > 0 {
		clientIP = ClientIP(req, trusted)
	} else {
		// ensure we pass only host portion
		host, _, err := net.SplitHostPort(req.RemoteAddr)
		if err == nil {
			clientIP = host
		}
	}
	if !limiter.Allow(clientIP) {
		writer.Header().Set("Retry-After", "1")
		writeError(writer, http.StatusTooManyRequests, "rate limit exceeded")
		return false
	}
	return true
}

// makeStatusHandler returns a handler that reports basic service information.
// It exercises the rate limiting and client IP extraction machinery that
// future fedimatch API endpoints will use.
func makeStatusHandler(
	limiter *ratelimit.Manager,
	trusted []*net.IPNet,
	logger *slog.Logger,
) http.HandlerFunc {
	return func(writer http.ResponseWriter, req *http.Request) {
		if !handleRateLimit(writer, req, limiter, trusted) {
			return
		}
		if logger != nil {
			logger.InfoContext(req.Context(), "http request",
				slog.String("method", req.Method),
				slog.String("remote", req.RemoteAddr),
				slog.String("path", req.URL.Path),
			)
		}
		if req.Method != http.MethodGet {
			writeError(writer, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		writeJSON(writer, http.StatusOK, api.StatusResponse{
			Status:    "ok",
			Service:   ServiceName,
			Timestamp: time.Now().Format(time.RFC3339),
		})
	}
}

// makeHealthHandler returns a simple healthcheck handler that responds 200 OK
// with a small JSON body. Useful for liveness/readiness probes.
func makeHealthHandler(logger *slog.Logger) http.HandlerFunc {
	return func(writer http.ResponseWriter, req *http.Request) {
		if logger != nil {
			logger.InfoContext(req.Context(), "http request",
				slog.String("method", req.Method),
				slog.String("remote", req.RemoteAddr),
				slog.String("path", req.URL.Path),
			)
		}
		writeJSON(writer, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// writeError writes a JSON ErrorResponse with the given HTTP status.
func writeError(writer http.ResponseWriter, status int, msg string) {
	writeJSON(writer, status, api.ErrorResponse{
		Status:    status,
		Error:     msg,
		Timestamp: time.Now().Format(time.RFC3339),
	})
}

// writeJSON writes the value as JSON with the given HTTP status code.
func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

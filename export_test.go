package fedimatch

import (
	"log/slog"
	"net/http"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/ratelimit"
)

// NewMuxForTest exposes the server handler tree to the external test
// package so the full wiring can be verified without binding a port.
func NewMuxForTest(cfg config.Config, logger *slog.Logger) *http.ServeMux {
	limiter := ratelimit.NewManager(cfg.Web.RateLimitRPS, cfg.Web.RateLimitBurst)
	return newMux(cfg, limiter, logger)
}

// DiscardLoggerForTest returns a logger that discards all output.
func DiscardLoggerForTest() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

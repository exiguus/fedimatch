// Package fedimatch provides the HTTP server startup logic. Command
// dispatch, configuration loading and logging setup live in internal/cli.
package fedimatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/handler"
	"github.com/exiguus/fedimatch/internal/ratelimit"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 10 * time.Second
	cleanupInterval   = 5 * time.Minute
)

// Run starts the HTTP server with the given configuration and blocks until
// an interrupt or SIGTERM arrives (or the server fails), then shuts down
// gracefully. Configuration loading and logger setup are the caller's job.
func Run(cfg config.Config, logger *slog.Logger) error {
	// initialize rate limiter from configuration
	limiter := ratelimit.NewManager(cfg.Web.RateLimitRPS, cfg.Web.RateLimitBurst)
	stopCleanup := make(chan struct{})
	defer close(stopCleanup)
	go limiter.Cleanup(cleanupInterval, stopCleanup)

	srv := &http.Server{
		Addr:              ":" + cfg.Web.Port,
		Handler:           newMux(cfg, limiter, logger),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("server started", slog.String("addr", srv.Addr))
		if serr := srv.ListenAndServe(); serr != nil && !errors.Is(serr, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("listen and serve: %w", serr)
			return
		}
		serveErr <- nil
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(quit)

	select {
	case <-quit:
	case err := <-serveErr:
		if err != nil {
			return err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	// call cancel before possible exit to ensure resources are released
	defer cancel()
	if derr := srv.Shutdown(ctx); derr != nil {
		return fmt.Errorf("server shutdown: %w", derr)
	}
	logger.Info("server exited properly")
	return nil
}

// newMux builds the request handler tree: the health and status endpoints
// plus the generated static website at the root path.
func newMux(cfg config.Config, limiter *ratelimit.Manager, logger *slog.Logger) *http.ServeMux {
	mux := http.NewServeMux()
	// pass logger to handler for request-level logging
	handler.Register(mux, limiter, cfg.Web.TrustedProxies, logger)
	// serve the generated static website at the root path
	handler.RegisterStatic(mux, storage.New(cfg.DataDir).SiteDir())
	return mux
}

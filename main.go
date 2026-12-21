// Package fedimatch provides the application entrypoint and server startup
// logic.
package fedimatch

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/handler"
	"github.com/exiguus/fedimatch/internal/ratelimit"
)

const (
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 10 * time.Second
	cleanupInterval   = 5 * time.Minute
)

// Run starts the HTTP server and registers the application handlers.
// It is exported so `cmd/fedimatch` can call into the package to produce the
// executable while allowing the core logic to be imported by other code.
func Run() {
	// create logger early so we can log during startup
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// load configuration from the gitignored .env file; real environment
	// variables take precedence.
	envFile := os.Getenv("ENV_FILE")
	if envFile == "" {
		envFile = config.DefaultEnvFile
	}
	if err := config.LoadDotEnv(envFile); err != nil {
		logger.Warn("failed to load env file", slog.String("path", envFile), slog.Any("err", err))
	}

	cfg, err := config.Load()
	if err != nil {
		logger.Warn("failed to parse TRUSTED_PROXIES", slog.Any("err", err))
	}

	mux := http.NewServeMux()
	// initialize rate limiter from configuration
	limiter := ratelimit.NewManager(cfg.Web.RateLimitRPS, cfg.Web.RateLimitBurst)
	stopCleanup := make(chan struct{})
	defer close(stopCleanup)
	go limiter.Cleanup(cleanupInterval, stopCleanup)

	// pass logger to handler for request-level logging
	handler.Register(mux, limiter, cfg.Web.TrustedProxies, logger)

	srv := &http.Server{
		Addr:              ":" + cfg.Web.Port,
		Handler:           mux,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
	}

	go func() {
		logger.Info("server started", slog.String("addr", srv.Addr))
		if serr := srv.ListenAndServe(); serr != nil && serr != http.ErrServerClosed {
			logger.Error("ListenAndServe failed", slog.Any("err", serr))
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	// call cancel before possible exit to ensure resources are released
	defer cancel()
	if derr := srv.Shutdown(ctx); derr != nil {
		logger.Error("server shutdown failed", slog.Any("err", derr))
		return
	}
	logger.Info("server exited properly")
}

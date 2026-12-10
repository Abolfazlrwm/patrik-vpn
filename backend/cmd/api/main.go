// Command api runs the PATRIK VPN control-plane API server.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/patrikvpn/patrik-vpn/backend/internal/app"
	"github.com/patrikvpn/patrik-vpn/backend/internal/config"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/logging"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	cfg, err := config.Load(os.Getenv)
	logger := logging.New(os.Stdout, "info")
	if err != nil {
		logger.Error("invalid configuration", "err", err)
		os.Exit(2)
	}
	logger = logging.New(os.Stdout, cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	opts := app.Options{}
	// Local labs register VPN nodes on private container addresses. Ignored in
	// production (app.Build also refuses it there).
	if os.Getenv("PATRIK_LAB_ALLOW_PRIVATE_NODE_IPS") == "true" && !cfg.IsProduction() {
		logger.Warn("LAB MODE: private VPN node addresses are accepted")
		opts.AllowPrivateNodeIPs = true
	}
	a, err := app.Build(ctx, cfg, opts)
	if err != nil {
		logger.Error("startup failed", "err", err)
		os.Exit(1)
	}
	defer a.Close()

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           a.Handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second, // node long-polls are capped at 25s
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	metrics := &http.Server{Addr: cfg.MetricsAddr, Handler: a.Metrics, ReadHeaderTimeout: 5 * time.Second}

	go func() {
		logger.Info("metrics listening", "addr", cfg.MetricsAddr)
		if err := metrics.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("metrics server failed", "err", err)
		}
	}()
	go func() {
		logger.Info("api listening", "addr", cfg.HTTPAddr, "env", cfg.Env, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("api server failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	_ = metrics.Shutdown(shutdownCtx)
}

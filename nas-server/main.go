package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"mihomo-studio-nas/internal/config"
	"mihomo-studio-nas/internal/mihomo"
	"mihomo-studio-nas/internal/server"
	"mihomo-studio-nas/internal/substore"
)

const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownTimeout   = 15 * time.Second
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe local /healthz endpoint and exit")
	flag.Parse()

	if *healthcheck {
		if err := runHealthcheck(); err != nil {
			os.Exit(1)
		}
		return
	}

	if err := run(); err != nil {
		slog.Error("nas server startup failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func runHealthcheck() error {
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8080"
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected healthz status: %d", resp.StatusCode)
	}
	return nil
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))
	slog.SetDefault(logger)

	store, err := substore.Open(cfg.DataDir, cfg.SubBaseURL)
	if err != nil {
		return fmt.Errorf("open subscription store: %w", err)
	}

	runner := mihomo.NewExecRunner(
		cfg.MihomoBinaryPath,
		cfg.MihomoGeodataDir,
		cfg.MihomoValidateTimeout,
		cfg.ValidateMaxConcurrency,
	)

	version, verErr := runner.Version(ctx)
	if verErr != nil {
		logger.Warn("mihomo binary unavailable at startup", slog.String("error", verErr.Error()))
	} else {
		logger.Info("mihomo binary ready", slog.String("version", version))
	}

	// Never log NAS_AUTH_PASSWORD, NAS_SESSION_SECRET, or any subscription token.
	if len(cfg.AuthPassword) < 12 {
		logger.Warn("NAS_AUTH_PASSWORD is shorter than 12 characters; consider using a stronger random password")
	}
	st := store.Status()
	logger.Info("nas server starting",
		slog.String("admin_port", cfg.Port),
		slog.String("sub_port", cfg.SubPort),
		slog.String("data_dir", cfg.DataDir),
		slog.Bool("sub_base_url_configured", cfg.SubBaseURL != ""),
		slog.Bool("sub_published", st.Published),
		slog.Bool("sub_active", st.Active),
		slog.Bool("username_required", cfg.AuthUsername != ""),
		slog.String("cookie_secure", cfg.CookieSecure),
		slog.Int64("validate_max_bytes", cfg.ValidateMaxBytes),
		slog.Int("validate_max_concurrency", cfg.ValidateMaxConcurrency),
		slog.String("validate_timeout", cfg.MihomoValidateTimeout.String()),
	)

	adminSrv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.New(cfg, runner, store, logger),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      config.ServerWriteTimeout,
		IdleTimeout:       idleTimeout,
	}

	subSrv := &http.Server{
		Addr:              ":" + cfg.SubPort,
		Handler:           server.NewSubscription(cfg, store, logger),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      config.ServerWriteTimeout,
		IdleTimeout:       idleTimeout,
	}

	errCh := make(chan error, 2)
	go func() {
		if err := adminSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("admin listener :%s: %w", cfg.Port, err)
			return
		}
		errCh <- nil
	}()
	go func() {
		if err := subSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("subscription listener :%s: %w", cfg.SubPort, err)
			return
		}
		errCh <- nil
	}()

	var serveErr error
	select {
	case serveErr = <-errCh:
	case <-ctx.Done():
	}

	logger.Info("shutting down gracefully")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	adminErr := adminSrv.Shutdown(shutdownCtx)
	subErr := subSrv.Shutdown(shutdownCtx)
	if serveErr != nil {
		return serveErr
	}
	if adminErr != nil {
		return fmt.Errorf("admin graceful shutdown: %w", adminErr)
	}
	if subErr != nil {
		return fmt.Errorf("subscription graceful shutdown: %w", subErr)
	}
	return nil
}

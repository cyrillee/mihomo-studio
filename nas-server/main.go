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

	// Never log NAS_AUTH_PASSWORD or NAS_SESSION_SECRET.
	logger.Info("nas server starting",
		slog.String("port", cfg.Port),
		slog.Bool("username_required", cfg.AuthUsername != ""),
		slog.String("cookie_secure", cfg.CookieSecure),
		slog.Int64("validate_max_bytes", cfg.ValidateMaxBytes),
		slog.Int("validate_max_concurrency", cfg.ValidateMaxConcurrency),
		slog.String("validate_timeout", cfg.MihomoValidateTimeout.String()),
	)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.New(cfg, runner, logger),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      config.ServerWriteTimeout,
		IdleTimeout:       idleTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("listen on :%s: %w", cfg.Port, err)
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	logger.Info("shutting down gracefully")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	return nil
}

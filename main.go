// Command install-pings receives anonymous usage pings and serves statistics.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/fclairamb/install-pings/internal/api"
	"github.com/fclairamb/install-pings/internal/config"
	"github.com/fclairamb/install-pings/internal/store"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	if err := run(logger); err != nil {
		logger.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("PINGS_DATABASE_URL: %w", err)
	}

	defer func() { _ = db.Close() }()

	server := &http.Server{
		Addr: cfg.Listen,
		Handler: api.New(api.Options{
			Store:          db,
			Projects:       cfg.Projects,
			IPSecret:       cfg.IPSecret,
			TrustedProxies: cfg.TrustedProxies,
			AdminToken:     cfg.AdminToken,
			Logger:         logger,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// net/http writes the peer's address in some of its messages, and an
		// address is never logged. Panics are logged by the api package.
		ErrorLog: log.New(io.Discard, "", 0),
	}

	failed := make(chan error, 1)

	go func() { failed <- server.ListenAndServe() }()

	logger.Info("listening", "address", cfg.Listen, "projects", cfg.Projects, "readAPI", cfg.AdminToken != "")

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	logger.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

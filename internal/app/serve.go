package app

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

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/logging"
)

// Run loads configuration, migrates, bootstraps the administrator and serves until SIGINT or SIGTERM.
// A second signal exits 1. The WhatsApp engine, jobs and sockets are not started in this milestone.
func Run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.SetDefault(logging.New(cfg))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	pool, sqlDB, err := db.Open(ctx, cfg.DatabaseURL)
	cancel()
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer pool.Close()
	defer func() { _ = sqlDB.Close() }()

	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	err = db.Migrate(migrateCtx, sqlDB, logging.WhatsmeowLogger(""))
	migrateCancel()
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	bootCtx, bootCancel := context.WithTimeout(context.Background(), time.Minute)
	err = auth.Bootstrap(bootCtx, pool, cfg)
	bootCancel()
	if err != nil {
		return err
	}

	api := httpapi.New(cfg, pool)
	defer api.Close()
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           api,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("HTTP server listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sig := make(chan os.Signal, 2)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sig)
	select {
	case err := <-errCh:
		return err
	case <-sig:
	}
	go func() {
		<-sig
		os.Exit(1)
	}()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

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

	"github.com/vance1852/enviro-report-hub/internal/auth"
	"github.com/vance1852/enviro-report-hub/internal/bootstrap"
	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/config"
	"github.com/vance1852/enviro-report-hub/internal/httpapi"
	"github.com/vance1852/enviro-report-hub/internal/service"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
	"github.com/vance1852/enviro-report-hub/internal/worker"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := sqlite.Open(rootCtx, cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer store.Close()
	current := clock.Real{}
	if cfg.BootstrapDemo {
		if err := bootstrap.Seed(rootCtx, store, current.Now()); err != nil {
			return err
		}
	}
	authService := auth.New(store, current, cfg.SessionTTL)
	reports := service.NewReports(store, current)
	inspections := service.NewInspections(store, current)
	enforcement := service.NewEnforcement(store, current)
	queries := service.NewQueries(store)
	api := httpapi.New(logger, store, authService, reports, inspections, enforcement, queries)

	server := &http.Server{
		Addr: cfg.Address, Handler: api.Handler(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}
	workerCtx, cancelWorker := context.WithCancel(rootCtx)
	defer cancelWorker()
	notifier := worker.NewNotifier(store, worker.LogSender{Logger: logger}, current, logger, cfg.WorkerPoll, cfg.WorkerLease, cfg.WorkerMaxAttempt)
	workerDone := make(chan error, 1)
	go func() { workerDone <- notifier.Run(workerCtx) }()
	serverDone := make(chan error, 1)
	go func() {
		logger.Info("http server listening", "address", cfg.Address)
		serverDone <- server.ListenAndServe()
	}()

	select {
	case <-rootCtx.Done():
	case err := <-serverDone:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case err := <-workerDone:
		if !errors.Is(err, context.Canceled) {
			return err
		}
	}
	cancelWorker()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return err
	}
	return nil
}
